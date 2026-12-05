package ctFile

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// defaultDownloadRetries 下载失败时的默认重试次数
const defaultDownloadRetries = 3

// CTFileDownloadOptions 文件下载参数
type CTFileDownloadOptions struct {
	File_id    string             // 文件ID
	Filename   string             // 本地保存路径，目录不存在会自动创建
	Progress   CTFileProgressFunc // 进度回调，可为 nil
	NoResume   bool               // 为 true 时忽略 .part 文件，重新完整下载
	Retries    int                // 下载失败重试次数，0 表示不重试
	RetryDelay time.Duration      // 重试间隔，0 时使用默认的 3 秒
}

// FileDownloadToFile 下载文件到本地，默认开启断点续传和失败重试。
//
// 下载过程中数据会先写入 “保存路径.part”，完整下载后再重命名为最终文件；
// 如果中途失败，下次调用会从 .part 文件已有大小处继续下载（需要服务端支持 Range）。
func (this *CTFileMethods) FileDownloadToFile(File_id, Filename string,
	onProgress CTFileProgressFunc) error {

	return this.FileDownloadWithOptions(CTFileDownloadOptions{
		File_id:  File_id,
		Filename: Filename,
		Progress: onProgress,
		Retries:  defaultDownloadRetries,
	})
}

// FileDownloadWithOptions 下载文件到本地，可配置断点续传、进度回调、重试次数等
func (this *CTFileMethods) FileDownloadWithOptions(opts CTFileDownloadOptions) error {
	return this.ctfile.fileDownloadWithOptions(this.isPublic, opts)
}

// FileDownloadToWriter 下载文件并写入实现了 io.Writer 的对象（不落盘、不支持断点续传）
func (this *CTFileMethods) FileDownloadToWriter(File_id string, w io.Writer,
	onProgress CTFileProgressFunc) (int64, error) {

	return this.ctfile.fileDownloadToWriter(this.isPublic, File_id, w, onProgress)
}

func (this *CTFile) fileDownloadWithOptions(IsPublic bool, opts CTFileDownloadOptions) error {
	if strings.TrimSpace(opts.File_id) == "" {
		return errors.New("文件ID不能为空")
	}

	if strings.TrimSpace(opts.Filename) == "" {
		return errors.New("保存路径不能为空")
	}

	fetchURL := func() (string, error) {
		return this.fileFetch_urlb(IsPublic, opts.File_id)
	}

	return downloadWithRetry(fetchURL, opts)
}

func (this *CTFile) fileDownloadToWriter(IsPublic bool, File_id string, w io.Writer,
	onProgress CTFileProgressFunc) (int64, error) {

	if w == nil {
		return 0, errors.New("写入目标不能为空")
	}

	downloadURL, err := this.fileFetch_urlb(IsPublic, File_id)
	if err != nil {
		return 0, err
	}

	if downloadURL == "" {
		return 0, errors.New("获取下载地址失败")
	}

	return downloadToWriter(downloadURL, w, onProgress)
}

// downloadWithRetry 反复获取下载地址并下载，失败时按配置重试。
// 每次重试都会重新调用 fetch_url，避免使用过期的下载地址。
func downloadWithRetry(fetchURL func() (string, error), opts CTFileDownloadOptions) error {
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

		downloadURL, err := fetchURL()
		if err != nil {
			return err
		}

		if downloadURL == "" {
			return errors.New("获取下载地址失败")
		}

		lastErr = downloadToFile(downloadURL, opts.Filename, opts)
		if lastErr == nil {
			return nil
		}

		var retryable *retryableError
		if !errors.As(lastErr, &retryable) {
			return lastErr
		}
	}

	return lastErr
}

// downloadToFile 下载单个文件到本地，支持基于 HTTP Range 的断点续传
func downloadToFile(downloadURL, filename string, opts CTFileDownloadOptions) error {
	partPath := filename + ".part"

	dir := filepath.Dir(filename)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}

	var offset int64
	if opts.NoResume {
		_ = os.Remove(partPath)
	} else if fi, err := os.Stat(partPath); err == nil && fi.Mode().IsRegular() {
		offset = fi.Size()
	}

	req, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		return err
	}

	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	res, err := ctFileHTTPClient.Do(req)
	if err != nil {
		return &retryableError{err: err}
	}
	defer res.Body.Close()

	total := int64(-1)
	flags := os.O_CREATE | os.O_WRONLY

	switch res.StatusCode {
	case http.StatusOK:
		// 服务端忽略了 Range（或本来就是新下载），从头写入
		offset = 0
		flags |= os.O_TRUNC
		total = res.ContentLength

	case http.StatusPartialContent:
		start, contentTotal, perr := parseContentRange(res.Header.Get("Content-Range"))
		if perr != nil {
			return perr
		}

		if start != offset {
			// 服务端返回的区间与本地 .part 不一致，删除后重试
			_ = os.Remove(partPath)
			return &retryableError{err: fmt.Errorf("下载区间不一致：本地 %d，服务端 %d", offset, start)}
		}

		flags |= os.O_APPEND
		total = contentTotal

	case http.StatusRequestedRangeNotSatisfiable:
		_, contentTotal, perr := parseContentRange(res.Header.Get("Content-Range"))
		if perr == nil && offset > 0 && contentTotal >= 0 && offset >= contentTotal {
			// .part 已经是完整文件
			reportTotal := contentTotal
			if reportTotal < 0 {
				reportTotal = 0
			}
			newProgressReporter(opts.Progress, CTFileProgressPhaseDownload,
				filepath.Base(filename), reportTotal).finish()
			return finalizeDownload(partPath, filename)
		}

		_ = os.Remove(partPath)
		return &retryableError{err: fmt.Errorf("下载失败(HTTP %d): %s", res.StatusCode, res.Status)}

	default:
		statusErr := fmt.Errorf("下载失败(HTTP %d): %s", res.StatusCode, res.Status)
		if res.StatusCode >= http.StatusInternalServerError || res.StatusCode == http.StatusTooManyRequests {
			return &retryableError{err: statusErr}
		}
		return statusErr
	}

	file, err := os.OpenFile(partPath, flags, 0644)
	if err != nil {
		return err
	}

	reportTotal := total
	if reportTotal < 0 {
		reportTotal = 0
	}

	reporter := newProgressReporter(opts.Progress, CTFileProgressPhaseDownload,
		filepath.Base(filename), reportTotal)
	if reporter != nil && offset > 0 {
		reporter.set(offset)
	}

	var reader io.Reader = res.Body
	if reporter != nil {
		reader = &progressReader{r: res.Body, p: reporter}
	}

	written, copyErr := io.Copy(file, reader)
	if copyErr != nil {
		_ = file.Close()
		return &retryableError{err: copyErr}
	}

	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	if total >= 0 && offset+written != total {
		return &retryableError{err: fmt.Errorf("下载不完整：%d/%d 字节", offset+written, total)}
	}

	reporter.finish()

	return finalizeDownload(partPath, filename)
}

// downloadToWriter 下载到 io.Writer，不支持断点续传
func downloadToWriter(downloadURL string, w io.Writer, onProgress CTFileProgressFunc) (int64, error) {
	req, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		return 0, err
	}

	res, err := ctFileHTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("下载失败(HTTP %d): %s", res.StatusCode, res.Status)
	}

	reportTotal := res.ContentLength
	if reportTotal < 0 {
		reportTotal = 0
	}

	reporter := newProgressReporter(onProgress, CTFileProgressPhaseDownload, "", reportTotal)

	var reader io.Reader = res.Body
	if reporter != nil {
		reader = &progressReader{r: res.Body, p: reporter}
	}

	written, err := io.Copy(w, reader)
	if err != nil {
		return written, err
	}

	reporter.finish()

	return written, nil
}

// parseContentRange 解析 “bytes 100-199/200” 或 “bytes */200” 格式
func parseContentRange(value string) (start, total int64, err error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return -1, -1, errors.New("响应缺少 Content-Range")
	}

	const prefix = "bytes "
	if !strings.HasPrefix(value, prefix) {
		return -1, -1, fmt.Errorf("无法解析 Content-Range: %s", value)
	}

	value = strings.TrimSpace(strings.TrimPrefix(value, prefix))
	parts := strings.SplitN(value, "/", 2)
	if len(parts) != 2 {
		return -1, -1, fmt.Errorf("无法解析 Content-Range: %s", value)
	}

	if parts[1] == "*" {
		total = -1
	} else {
		total, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return -1, -1, fmt.Errorf("无法解析 Content-Range: %s", value)
		}
	}

	start = -1
	if parts[0] != "*" {
		rangeParts := strings.SplitN(parts[0], "-", 2)
		start, err = strconv.ParseInt(rangeParts[0], 10, 64)
		if err != nil {
			return -1, -1, fmt.Errorf("无法解析 Content-Range: %s", value)
		}
	}

	return start, total, nil
}

// finalizeDownload 把 .part 文件重命名为最终文件
func finalizeDownload(partPath, filename string) error {
	if err := os.Remove(filename); err != nil && !os.IsNotExist(err) {
		return err
	}

	return os.Rename(partPath, filename)
}
