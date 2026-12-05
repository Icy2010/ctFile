package ctFile

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	// defaultRetryDelay 上传/下载失败后的默认重试间隔
	defaultRetryDelay = 3 * time.Second
	// defaultUploadRetries 上传失败时的默认重试次数
	defaultUploadRetries = 2
	// maxResponseBodySize 上传接口返回内容的读取上限
	maxResponseBodySize = 1 << 20
)

// ctFileHTTPClient 上传/下载使用的 HTTP 客户端。
// 不设置整体 Timeout，避免大文件传输被 Go 的默认超时中断。
var ctFileHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
	},
}

// retryableError 标记可以安全重试的错误（网络错误、HTTP 5xx、429）
type retryableError struct {
	err error
}

func (e *retryableError) Error() string {
	return e.err.Error()
}

func (e *retryableError) Unwrap() error {
	return e.err
}

// CTFileUploadOptions 文件上传参数
type CTFileUploadOptions struct {
	Folder_id  string             // 目标文件夹ID，根目录为 "0"
	Filename   string             // 本地文件路径；FileUploadBytes 时为对外的文件名
	Progress   CTFileProgressFunc // 进度回调，可为 nil
	Retries    int                // 上传失败重试次数，0 表示不重试
	RetryDelay time.Duration      // 重试间隔，0 时使用默认的 3 秒
}

// fileUpload 上传本地文件（保持原有 API，内部改为流式上传）
func (this *CTFile) fileUpload(IsPublic bool, Folder_id, Filename string) (*CTFileUploadResult, error) {
	return this.fileUploadWithOptions(IsPublic, CTFileUploadOptions{
		Folder_id: Folder_id,
		Filename:  Filename,
		Retries:   defaultUploadRetries,
	})
}

// fileUploadBytes 上传内存数据（保持原有 API）
func (this *CTFile) fileUploadBytes(IsPublic bool, Folder_id, Filename string, buf []byte) (*CTFileUploadResult, error) {
	return this.fileUploadBytesWithOptions(IsPublic, CTFileUploadOptions{
		Folder_id: Folder_id,
		Filename:  Filename,
		Retries:   defaultUploadRetries,
	}, buf)
}

func (this *CTFile) fileUploadWithOptions(IsPublic bool, opts CTFileUploadOptions) (*CTFileUploadResult, error) {
	if strings.TrimSpace(opts.Filename) == "" {
		return nil, errors.New("文件名不能为空")
	}

	checksum, size, err := fileMD5WithProgress(opts.Filename, opts.Progress)
	if err != nil {
		return nil, err
	}

	if err := this.checkFileSize(size); err != nil {
		return nil, err
	}

	uploadURL, err := this.prepareUpload(IsPublic, opts.Folder_id, opts.Filename, checksum, size)
	if err != nil {
		return nil, err
	}

	open := func() (io.ReadCloser, int64, error) {
		file, err := os.Open(opts.Filename)
		if err != nil {
			return nil, 0, err
		}
		return file, size, nil
	}

	return uploadWithRetry(uploadURL, opts, open)
}

func (this *CTFile) fileUploadBytesWithOptions(IsPublic bool, opts CTFileUploadOptions, buf []byte) (*CTFileUploadResult, error) {
	if strings.TrimSpace(opts.Filename) == "" {
		return nil, errors.New("文件名不能为空")
	}

	size := int64(len(buf))
	if err := this.checkFileSize(size); err != nil {
		return nil, err
	}

	uploadURL, err := this.prepareUpload(IsPublic, opts.Folder_id, opts.Filename, bytes_md5(buf), size)
	if err != nil {
		return nil, err
	}

	open := func() (io.ReadCloser, int64, error) {
		return io.NopCloser(bytes.NewReader(buf)), size, nil
	}

	return uploadWithRetry(uploadURL, opts, open)
}

// prepareUpload 调用城通接口获取 upload_url
func (this *CTFile) prepareUpload(IsPublic bool, Folder_id, Filename, checksum string, size int64) (string, error) {
	Data := map[string]interface{}{
		"session":   this.token,
		"folder_id": Folder_id,
		"checksum":  checksum + fmt.Sprintf(`-%d`, size),
		"size":      size,
		"name":      extractFilename(Filename),
	}

	uploadURL := ""
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/upload`, public_private(IsPublic)), Data,
		func(JO gjson.Result) error {
			if JO.Get("exists").Int() > 0 {
				return fmt.Errorf("文件已经存在了,无需上传")
			}

			uploadURL = JO.Get("upload_url").String()
			if uploadURL == "" {
				return errors.New("未获取到上传地址")
			}
			return nil
		})

	return uploadURL, err
}

// checkFileSize 根据账号信息预检单文件大小，尽量在上传前就给出明确提示
func (this *CTFile) checkFileSize(size int64) error {
	if this.Profile.Max_filesize > 0 && size > this.Profile.Max_filesize {
		return fmt.Errorf("文件大小 %s 超过账号允许的单文件上限 %s",
			formatFileSize(size), formatFileSize(this.Profile.Max_filesize))
	}

	return nil
}

// uploadWithRetry 打开数据源并上传，失败时按配置重试
func uploadWithRetry(uploadURL string, opts CTFileUploadOptions,
	open func() (io.ReadCloser, int64, error)) (*CTFileUploadResult, error) {

	delay := opts.RetryDelay
	if delay <= 0 {
		delay = defaultRetryDelay
	}

	retries := opts.Retries
	if retries < 0 {
		retries = 0
	}

	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			time.Sleep(delay)
		}

		src, size, err := open()
		if err != nil {
			return nil, err
		}

		result, err := uploadToURL(uploadURL, opts.Filename, src, size, opts.Progress)
		_ = src.Close()
		if err == nil {
			return result, nil
		}

		lastErr = err

		var retryable *retryableError
		if !errors.As(err, &retryable) {
			return nil, err
		}
	}

	return nil, lastErr
}

// uploadToURL 以流式 multipart/form-data 方式上传数据。
//
// 这里不会把文件内容读入内存：请求体由「multipart 头部 + 文件流 + 结束分隔符」
// 组合而成，并精确计算 Content-Length，因此内存占用与文件大小无关。
func uploadToURL(uploadURL, fileName string, src io.Reader, size int64,
	onProgress CTFileProgressFunc) (*CTFileUploadResult, error) {

	if uploadURL == "" {
		return nil, errors.New("上传地址为空")
	}

	if size < 0 {
		return nil, errors.New("文件大小不正确")
	}

	var head bytes.Buffer
	writer := multipart.NewWriter(&head)

	if err := writer.WriteField("name", extractFilename(fileName)); err != nil {
		return nil, err
	}

	if err := writer.WriteField("filesize", strconv.FormatInt(size, 10)); err != nil {
		return nil, err
	}

	if _, err := writer.CreateFormFile("file", filepath.Base(fileName)); err != nil {
		return nil, err
	}

	contentType := writer.FormDataContentType()
	epilogue := []byte("\r\n--" + writer.Boundary() + "--\r\n")
	headBytes := head.Bytes()

	reporter := newProgressReporter(onProgress, CTFileProgressPhaseUpload, filepath.Base(fileName), size)
	var fileReader io.Reader = src
	if reporter != nil {
		fileReader = &progressReader{r: src, p: reporter}
	}

	body := io.MultiReader(bytes.NewReader(headBytes), fileReader, bytes.NewReader(epilogue))

	req, err := http.NewRequest(http.MethodPost, uploadURL, body)
	if err != nil {
		return nil, err
	}

	// 精确的 Content-Length，避免出现 chunked 传输导致上传服务端不认
	req.ContentLength = int64(len(headBytes)) + size + int64(len(epilogue))
	req.Header.Set("Content-Type", contentType)

	res, err := ctFileHTTPClient.Do(req)
	if err != nil {
		return nil, &retryableError{err: err}
	}
	defer res.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBodySize))
	if err != nil {
		return nil, &retryableError{err: err}
	}

	if res.StatusCode != http.StatusOK {
		message := strings.TrimSpace(string(respBody))
		if jo := gjson.ParseBytes(respBody); jo.Get("message").Exists() {
			message = jo.Get("message").String()
		}

		err := fmt.Errorf("上传失败(HTTP %d): %s", res.StatusCode, message)
		if res.StatusCode >= http.StatusInternalServerError || res.StatusCode == http.StatusTooManyRequests {
			return nil, &retryableError{err: err}
		}
		return nil, err
	}

	jo := gjson.ParseBytes(respBody)
	if !jo.Exists() {
		return nil, errors.New("返回JSON格式不正确")
	}

	if jo.Get("code").Int() != 200 {
		return nil, errors.New(jo.Get("message").String())
	}

	result := CTFileUploadResult{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, err
	}

	reporter.finish()

	return &result, nil
}

// fileMD5WithProgress 流式计算文件 MD5，并返回文件大小
func fileMD5WithProgress(Filename string, onProgress CTFileProgressFunc) (string, int64, error) {
	file, err := os.Open(Filename)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()

	fi, err := file.Stat()
	if err != nil {
		return "", 0, err
	}

	if fi.IsDir() {
		return "", 0, fmt.Errorf("%s 是目录，不能上传", Filename)
	}

	size := fi.Size()
	reporter := newProgressReporter(onProgress, CTFileProgressPhaseChecksum, filepath.Base(Filename), size)

	var reader io.Reader = file
	if reporter != nil {
		reader = &progressReader{r: file, p: reporter}
	}

	_md5 := md5.New()
	if _, err := io.Copy(_md5, reader); err != nil {
		return "", 0, err
	}

	reporter.finish()

	return hex.EncodeToString(_md5.Sum(nil)), size, nil
}

func bytes_md5(buf []byte) string {
	_md5 := md5.New()
	_md5.Write(buf)
	return hex.EncodeToString(_md5.Sum(nil))
}

func extractFilename(path string) string {
	_, fileName := filepath.Split(path)
	return fileName
}

// formatFileSize 把字节数格式化为易读字符串
func formatFileSize(size int64) string {
	const unit = int64(1024)
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}

	div, exp := unit, 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.2f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}

// FileUpload 上传本地文件。
//
// 文件内容是流式读取的，不会整体载入内存，可以上传大文件。
func (this *CTFileMethods) FileUpload(Folder_id, Filename string) (*CTFileUploadResult, error) {
	return this.ctfile.fileUpload(this.isPublic, Folder_id, Filename)
}

// FileUploadWithProgress 上传本地文件，并回调上传进度
func (this *CTFileMethods) FileUploadWithProgress(Folder_id, Filename string,
	onProgress CTFileProgressFunc) (*CTFileUploadResult, error) {

	return this.FileUploadWithOptions(CTFileUploadOptions{
		Folder_id: Folder_id,
		Filename:  Filename,
		Progress:  onProgress,
		Retries:   defaultUploadRetries,
	})
}

// FileUploadWithOptions 上传本地文件，可配置进度回调、重试次数等
func (this *CTFileMethods) FileUploadWithOptions(opts CTFileUploadOptions) (*CTFileUploadResult, error) {
	return this.ctfile.fileUploadWithOptions(this.isPublic, opts)
}

// FileUploadBytes 上传内存数据
func (this *CTFileMethods) FileUploadBytes(Folder_id, Filename string, buf []byte) (*CTFileUploadResult, error) {
	return this.ctfile.fileUploadBytes(this.isPublic, Folder_id, Filename, buf)
}

// FileUploadBytesWithProgress 上传内存数据，并回调上传进度
func (this *CTFileMethods) FileUploadBytesWithProgress(Folder_id, Filename string, buf []byte,
	onProgress CTFileProgressFunc) (*CTFileUploadResult, error) {

	return this.ctfile.fileUploadBytesWithOptions(this.isPublic, CTFileUploadOptions{
		Folder_id: Folder_id,
		Filename:  Filename,
		Progress:  onProgress,
		Retries:   defaultUploadRetries,
	}, buf)
}
