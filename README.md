![image](https://github.com/Icy2010/ZeligCTFile/blob/main/zelig.ctfile.jpg)
# ctFile
#### 城通网盘的API Go语言实现 
#### 作者 Icy 
#### Web http://zelig.cn

> **2026.12.5 更新（不兼容旧版本）**
> - 导出类型统一去掉 `T` 前缀：`TCTFile` → `CTFile`、`TCTFileProgress` → `CTFileProgress`、`TCTFileUploadOptions` → `CTFileUploadOptions` …
> - 上传改为流式传输，大文件不再整体读入内存
> - 新增上传/下载进度回调与下载断点续传

## 目前实现的
1. EMail 登录 ✔
2. Token 登录  ✔
3. 获取用户信息 ✔
4. 获取网盘容量 ✔
5. 获取网盘直连流量 ✔
6. 创建文件夹 ✔
7. 获取文件夹信息 ✔
8. 获取文件夹列表 ✔
9. 修改文件夹信息 ✔
10. 获取文件列表 ✔
11. 获取指定文件列表 ✔
12. 文件上传完成 ✔
13. 获取文件信息 ✔ 
14. 获取收入信息 ✔
15. 文件下载 / 断点续传 ✔
16. 上传、下载进度回调 ✔

```golang
package main

import (
	"fmt"
	z "github.com/Icy2010/ctFile"
)

func FileList(ctfile z.CTFile) {
	files, err := ctfile.PublicCloud().FileList("d41982115", 0, 0, "", "", "")
	if err == nil {
		for i := 0; i < len(files); i++ {
			fmt.Println(files[i])
		}
	} else {
		fmt.Println(err)
	}
}

func FileListFromIds(ctfile z.CTFile) {
	files, err := ctfile.PublicCloud().FileIdsList([]string{"d41982115", "d39859968"})
	if err == nil {
		for i := 0; i < len(files); i++ {
			fmt.Println(files[i])
		}
	} else {
		fmt.Println(err)
	}
}

func main() {

	var ctfile z.CTFile
	err := ctfile.LoginFromToken("d11e6b01e40daa604280000c199d4f16")
	if err == nil {

		fmt.Println(ctfile.Quota)
		fmt.Println(ctfile.Bandwidth)
		fmt.Println(ctfile.Profile)
		//基本信息

		FileList(ctfile)

		FileListFromIds(ctfile)
		//文件列取

		forders, e := ctfile.PublicCloud().FolderList(`d0`)
		if e == nil {
			for i := 0; i < len(forders); i++ {
				fmt.Println(forders[i])
			}
			//.........................
			
			// 其他的实现 
		} else {
			fmt.Println(e)
		}
		//列取文件夹
	} else {
		fmt.Println(err)
	}
}

```

### 上传 / 下载进度与断点续传

```go
package main

import (
	"fmt"
	"io"
	"time"

	z "github.com/Icy2010/ctFile"
)

// 进度回调：Phase 为 checksum / upload / download
func onProgress(p z.CTFileProgress) {
	fmt.Printf("[%s] %s %.2f%% (%d/%d)\n",
		p.Phase, p.FileName, p.Percent, p.Current, p.Total)
}

func transfer(ctfile z.CTFile) {
	// 上传本地文件（流式读取，大文件不会整块载入内存）
	res, err := ctfile.PrivateCloud().FileUploadWithProgress("0", "./big.iso", onProgress)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Id, res.Name, res.Size)

	// 下载到本地文件，默认开启失败重试与断点续传
	err = ctfile.PrivateCloud().FileDownloadToFile("123456", "./big.iso", onProgress)
	if err != nil {
		fmt.Println(err)
	}
}

// 更精细的上传控制
func uploadWithOptions(ctfile z.CTFile) {
	_, err := ctfile.PrivateCloud().FileUploadWithOptions(z.CTFileUploadOptions{
		Folder_id:  "0",
		Filename:   "./big.iso",
		Progress:   onProgress,
		Retries:    2,
		RetryDelay: 3 * time.Second,
	})
	fmt.Println(err)
}

// 更精细的下载控制
func downloadWithOptions(ctfile z.CTFile) {
	err := ctfile.PrivateCloud().FileDownloadWithOptions(z.CTFileDownloadOptions{
		File_id:    "123456",
		Filename:   "./big.iso",
		Progress:   onProgress,
		NoResume:   false, // true 表示忽略 .part 文件，重新完整下载
		Retries:    3,
		RetryDelay: 3 * time.Second,
	})
	fmt.Println(err)
}

// 不落盘，直接写入 io.Writer（例如交给其它处理流程）
func downloadToWriter(ctfile z.CTFile, w io.Writer) {
	n, err := ctfile.PrivateCloud().FileDownloadToWriter("123456", w, onProgress)
	fmt.Println(n, err)
}
```

下载时数据会先写入 `保存路径.part`，下载完成后再重命名为最终文件；中途失败后再次调用会从 `.part`
已有大小处通过 HTTP `Range` 继续下载（服务端不支持 Range 时会自动从头下载）。

* 2025.7.2x 城通网盘大升级 终于把上传的返回改了。
* 原来家在返回的内容内，有一个文件ID，最早未记得还会出现很多空格什么的
* 这次是修改了 希望别改了也。
* 这里声明的新的返回JSON如下：

```go
type CTFileUploadResult struct {
Id          int64  `json:"id,omitempty"`
Name        string `json:"name,omitempty"`
Size        int    `json:"size,omitempty"`
Time        int    `json:"time,omitempty"`
Userid      int    `json:"userid,omitempty"`
FolderId    int    `json:"folderid,omitempty"`
WorkspaceId int    `json:"workspaceid,omitempty"`
}
```