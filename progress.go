package ctFile

import (
	"io"
	"time"
)

// 进度回调所处的阶段
const (
	CTFileProgressPhaseChecksum = "checksum" // 计算文件校验值（MD5）
	CTFileProgressPhaseUpload   = "upload"   // 上传文件内容
	CTFileProgressPhaseDownload = "download" // 下载文件内容
)

// CTFileProgress 上传/下载进度
type CTFileProgress struct {
	Phase    string  // 当前阶段，见 CTFileProgressPhase* 常量
	FileName string  // 文件名
	Current  int64   // 已完成字节数
	Total    int64   // 总字节数，未知时为 0
	Percent  float64 // 完成百分比（0-100），Total 未知时为 0
}

// CTFileProgressFunc 进度回调函数
//
// 回调在调用上传/下载方法的同一个 goroutine 中执行，不需要额外加锁；
// 但请不要在回调中做耗时操作，否则会拖慢传输速度。
type CTFileProgressFunc func(progress CTFileProgress)

// progressReportInterval 进度回调的最小间隔，避免小缓冲区读写导致回调过于频繁
const progressReportInterval = 100 * time.Millisecond

type progressReporter struct {
	fn         CTFileProgressFunc
	phase      string
	fileName   string
	total      int64
	current    int64
	finished   bool
	lastReport time.Time
}

func newProgressReporter(fn CTFileProgressFunc, phase, fileName string, total int64) *progressReporter {
	if fn == nil {
		return nil
	}

	return &progressReporter{
		fn:       fn,
		phase:    phase,
		fileName: fileName,
		total:    total,
	}
}

func (r *progressReporter) emit() {
	progress := CTFileProgress{
		Phase:    r.phase,
		FileName: r.fileName,
		Current:  r.current,
		Total:    r.total,
	}

	if r.total > 0 {
		progress.Percent = float64(r.current) / float64(r.total) * 100
		if progress.Percent > 100 {
			progress.Percent = 100
		}
	}

	r.lastReport = time.Now()
	r.fn(progress)
}

// add 累加已完成字节数，并按时间间隔节流上报
func (r *progressReporter) add(n int64) {
	if r == nil || n <= 0 {
		return
	}

	r.current += n

	full := r.total > 0 && r.current >= r.total
	if full || time.Since(r.lastReport) >= progressReportInterval {
		r.finished = full
		r.emit()
	}
}

// set 直接设置已完成字节数（用于断点续传时先上报已有进度）
func (r *progressReporter) set(current int64) {
	if r == nil {
		return
	}

	r.current = current
	if r.total > 0 && r.current >= r.total {
		r.finished = true
	}
	r.emit()
}

// finish 强制上报最终进度（避免 100% 时因为节流没有回调）
func (r *progressReporter) finish() {
	if r == nil || r.finished {
		return
	}

	if r.total > 0 {
		r.current = r.total
	}
	r.finished = true
	r.emit()
}

type progressReader struct {
	r io.Reader
	p *progressReporter
}

func (pr *progressReader) Read(buf []byte) (int, error) {
	n, err := pr.r.Read(buf)
	pr.p.add(int64(n))
	return n, err
}
