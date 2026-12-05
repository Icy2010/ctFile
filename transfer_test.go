package ctFile

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadToURLStreamsMultipart(t *testing.T) {
	data := bytes.Repeat([]byte("ctFile-upload-test"), 200000) // 约 3.4MB

	var mu sync.Mutex
	var gotName, gotSize string
	var gotFile []byte
	var gotContentLength int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			t.Errorf("解析 multipart 失败: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		file, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("读取文件字段失败: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()

		fileData, err := io.ReadAll(file)
		if err != nil {
			t.Errorf("读取上传内容失败: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		mu.Lock()
		gotName = r.FormValue("name")
		gotSize = r.FormValue("filesize")
		gotFile = fileData
		gotContentLength = r.ContentLength
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"code":200,"id":123,"name":%q,"size":%d}`, gotName, len(fileData))
	}))
	defer srv.Close()

	var events []CTFileProgress
	onProgress := func(p CTFileProgress) {
		events = append(events, p)
	}

	result, err := uploadToURL(srv.URL, "/tmp/子目录/测试.bin", bytes.NewReader(data), int64(len(data)), onProgress)
	if err != nil {
		t.Fatalf("uploadToURL 失败: %v", err)
	}

	if result.Id != 123 {
		t.Fatalf("返回结果不正确: %+v", result)
	}

	mu.Lock()
	defer mu.Unlock()

	if gotName != "测试.bin" {
		t.Fatalf("name 字段不正确: %q", gotName)
	}

	if gotSize != strconv.Itoa(len(data)) {
		t.Fatalf("filesize 字段不正确: %q != %d", gotSize, len(data))
	}

	if !bytes.Equal(gotFile, data) {
		t.Fatalf("服务端收到的文件内容与原始内容不一致")
	}

	// 必须是流式上传：Content-Length 已知且大于文件本身（包含 multipart 包装）
	if gotContentLength <= int64(len(data)) {
		t.Fatalf("Content-Length 不正确: %d", gotContentLength)
	}

	if len(events) == 0 {
		t.Fatal("没有收到进度回调")
	}

	last := events[len(events)-1]
	if last.Phase != CTFileProgressPhaseUpload {
		t.Fatalf("进度阶段不正确: %s", last.Phase)
	}
	if last.Current != int64(len(data)) || last.Total != int64(len(data)) || last.Percent != 100 {
		t.Fatalf("最终进度不正确: %+v", last)
	}

	for i := 1; i < len(events); i++ {
		if events[i].Current < events[i-1].Current {
			t.Fatalf("进度出现回退: %d -> %d", events[i-1].Current, events[i].Current)
		}
	}
}

func TestFileMD5WithProgress(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 100000) // 1MB
	path := filepath.Join(t.TempDir(), "md5.bin")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	var events []CTFileProgress
	got, size, err := fileMD5WithProgress(path, func(p CTFileProgress) {
		events = append(events, p)
	})
	if err != nil {
		t.Fatalf("计算 MD5 失败: %v", err)
	}

	want := md5.Sum(data)
	if got != hex.EncodeToString(want[:]) {
		t.Fatalf("MD5 不正确: %s", got)
	}

	if size != int64(len(data)) {
		t.Fatalf("文件大小不正确: %d", size)
	}

	if len(events) == 0 {
		t.Fatal("没有收到进度回调")
	}

	last := events[len(events)-1]
	if last.Phase != CTFileProgressPhaseChecksum || last.Current != size || last.Percent != 100 {
		t.Fatalf("最终进度不正确: %+v", last)
	}

	// 不传回调时也不能 panic
	if _, _, err := fileMD5WithProgress(path, nil); err != nil {
		t.Fatalf("无进度回调时计算 MD5 失败: %v", err)
	}
}

func TestDownloadToFileResume(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1MB
	total := int64(len(data))

	var mu sync.Mutex
	var ranges []string
	var requests int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHeader := r.Header.Get("Range")

		mu.Lock()
		ranges = append(ranges, rangeHeader)
		mu.Unlock()

		var start int64
		if rangeHeader != "" {
			if _, err := fmt.Sscanf(rangeHeader, "bytes=%d-", &start); err != nil {
				t.Errorf("Range 头格式不正确: %q", rangeHeader)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}

		end := total - 1
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		if start > 0 {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}

		// 第一次请求只发送一半数据后断开连接，模拟网络中断
		if atomic.AddInt32(&requests, 1) == 1 {
			half := (end - start + 1) / 2
			if _, err := w.Write(data[start : start+half]); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}

		_, _ = w.Write(data[start:])
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "resume.bin")

	var events []CTFileProgress
	err := downloadWithRetry(func() (string, error) {
		return srv.URL, nil
	}, CTFileDownloadOptions{
		File_id:    "1",
		Filename:   dest,
		Progress:   func(p CTFileProgress) { events = append(events, p) },
		Retries:    3,
		RetryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("断点续传失败: %v", err)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, data) {
		t.Fatalf("下载内容不一致: %d/%d 字节", len(got), len(data))
	}

	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part 文件没有被清理: %v", err)
	}

	mu.Lock()
	captured := append([]string(nil), ranges...)
	mu.Unlock()

	if len(captured) < 2 {
		t.Fatalf("没有触发重试: %v", captured)
	}

	if captured[0] != "" {
		t.Fatalf("首次请求不应该带 Range: %q", captured[0])
	}

	var resumeOffset int64
	if _, err := fmt.Sscanf(captured[1], "bytes=%d-", &resumeOffset); err != nil {
		t.Fatalf("续传请求的 Range 头不正确: %q", captured[1])
	}

	if resumeOffset <= 0 || resumeOffset >= total {
		t.Fatalf("续传偏移不正确: %d", resumeOffset)
	}

	if len(events) == 0 {
		t.Fatal("没有收到进度回调")
	}

	last := events[len(events)-1]
	if last.Phase != CTFileProgressPhaseDownload || last.Current != total || last.Percent != 100 {
		t.Fatalf("最终进度不正确: %+v", last)
	}

	for i := 1; i < len(events); i++ {
		if events[i].Current < events[i-1].Current {
			t.Fatalf("进度出现回退: %d -> %d", events[i-1].Current, events[i].Current)
		}
	}
}

func TestDownloadToFileServerIgnoresRange(t *testing.T) {
	data := []byte("0123456789abcdef")
	dest := filepath.Join(t.TempDir(), "ignore-range.bin")

	if err := os.WriteFile(dest+".part", []byte("garbage"), 0644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotRange string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotRange = r.Header.Get("Range")
		mu.Unlock()

		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	err := downloadWithRetry(func() (string, error) {
		return srv.URL, nil
	}, CTFileDownloadOptions{
		File_id:    "1",
		Filename:   dest,
		Retries:    1,
		RetryDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}

	mu.Lock()
	capturedRange := gotRange
	mu.Unlock()

	if capturedRange != "bytes=7-" {
		t.Fatalf("续传请求的 Range 头不正确: %q", capturedRange)
	}

	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, data) {
		t.Fatalf("服务端忽略 Range 时应该完整覆盖，实际为 %q", got)
	}

	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part 文件没有被清理: %v", err)
	}
}

func TestCheckFileSize(t *testing.T) {
	ctfile := &CTFile{Profile: CTFileUserProfile{Max_filesize: 25000000000}}

	if err := ctfile.checkFileSize(1088095172); err != nil {
		t.Fatalf("1GB 文件不应超过上限: %v", err)
	}

	if err := ctfile.checkFileSize(25000000001); err == nil {
		t.Fatal("超过单文件上限时应该返回错误")
	}

	// 账号信息未返回上限时不做限制
	empty := &CTFile{}
	if err := empty.checkFileSize(1 << 40); err != nil {
		t.Fatalf("上限未知时不应限制: %v", err)
	}
}

func TestParseContentRange(t *testing.T) {
	cases := []struct {
		value string
		start int64
		total int64
		ok    bool
	}{
		{"bytes 100-199/200", 100, 200, true},
		{"bytes 0-0/1", 0, 1, true},
		{"bytes */200", -1, 200, true},
		{"bytes 0-99/*", 0, -1, true},
		{"", 0, 0, false},
		{"items 0-99/100", 0, 0, false},
		{"bytes 0-99", 0, 0, false},
		{"bytes */abc", 0, 0, false},
	}

	for _, c := range cases {
		start, total, err := parseContentRange(c.value)
		if c.ok {
			if err != nil {
				t.Fatalf("%q 解析失败: %v", c.value, err)
			}
			if start != c.start || total != c.total {
				t.Fatalf("%q 解析结果不正确: start=%d total=%d", c.value, start, total)
			}
			continue
		}

		if err == nil {
			t.Fatalf("%q 应该解析失败", c.value)
		}
	}
}
