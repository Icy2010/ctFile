package ctFile

/*
    2026.12.5 - 导出类型去掉 Delphi 风格的 T 前缀（TCTFile* → CTFile*，不兼容旧版本）；
                上传改为流式传输（大文件不再整体读入内存），增加上传/下载进度回调、下载断点续传。
    2025.8.1 - 增加文件上传子缓冲区
    2025.7.31 - 更新了上传返回.

	城通网盘的 API 实现  http://openapi.ctfile.com/
    作者 Icy
    Web zelig.cn

	目前实现的
	EMail 登录 ✔
    Token 登录 ✔
	获取用户信息 ✔
	获取网盘容量 ✔
	获取网盘直连流量 ✔
	创建文件夹 ✔
	获取文件夹信息 ✔
	获取文件夹列表 ✔
	修改文件夹信息 ✔
	获取文件列表 ✔
	获取指定文件列表 ✔
    文件上传 ✔
    文件下载（进度回调 / 断点续传） ✔
*/

import (
	"fmt"

	"github.com/kirinlabs/HttpRequest"
	"github.com/tidwall/gjson"
)

type CTFileUserProfile struct {
	User_id      int    `json:"user_id,omitempty"`      //用户ID
	User_name    string `json:"user_name,omitempty"`    //用户名
	Nick_name    string `json:"nick_name,omitempty"`    //昵称
	Group_type   int    `json:"group_type,omitempty"`   //会员类型
	Group_name   string `json:"group_name,omitempty"`   //会员名称
	Has_avatar   int    `json:"has_avatar,omitempty"`   //是否有头像
	Reg_time     int64  `json:"reg_time,omitempty"`     //注册时间
	Is_vip       bool   `json:"is_vip,omitempty"`       //是否为VIP
	Is_realname  bool   `json:"is_realname,omitempty"`  //是否已经通过实名验证
	Avatar_url   string `json:"avatar_url,omitempty"`   //头像url
	Max_filesize int64  `json:"max_filesize,omitempty"` //单文件最大容量（bytes）
}

type CTFileQuota struct {
	Max_storage         int64 `json:"max_storage,omitempty"`         //公有云总容量 （bytes）
	Max_private_storage int64 `json:"max_private_storage,omitempty"` //私有云总容量 （bytes）
	Space_used          int64 `json:"space_used,omitempty"`          //公有云已用容量 （bytes）
	Private_space_used  int64 `json:"private_space_used,omitempty"`  //私有云已用容量 （bytes）
	Total_files         int   `json:"total_files,omitempty"`         //公有云总文件数
	Total_private_files int   `json:"total_private_files,omitempty"` //私有云总文件数
}

type CTFileBandwidth struct {
	Bandwith_total     int64 `json:"bandwith_total,omitempty"`     //直连总流量（bytes）
	Bandwith_remaining int64 `json:"bandwith_remaining,omitempty"` //直连剩余流量（bytes）
	Bandwith_used      int64 `json:"bandwith_used,omitempty"`      //直连已用流量（bytes）
	Max_yun            int64 `json:"max_yun,omitempty"`            //总共云处理数
}

type CTFileFolder struct {
	Key  string `json:"key,omitempty"`
	Icon string `json:"icon,omitempty"`
	Name string `json:"name,omitempty"`
	Date int64  `json:"date,omitempty"`
}

type CTFileFolders = []CTFileFolder

type CTFileFolderMeta struct {
	Key       string `json:"key,omitempty"`       //文件ID
	Icon      string `json:"icon,omitempty"`      //文件图标
	Name      string `json:"name,omitempty"`      //文件名称
	Is_hidden int    `json:"is_hidden,omitempty"` //是否在父目录隐藏
	Path      string `json:"path,omitempty"`      //文件夹位置
}

type CTFileFolderFiles = []CTFileFolderFile

type CTFileFolderFile struct {
	Key    string `json:"key,omitempty"`    //文件ID
	Icon   string `json:"icon,omitempty"`   //文件图标
	Imgsrc string `json:"imgsrc,omitempty"` //视频/图片的缩略图URL
	Name   string `json:"name,omitempty"`   //文件名称
	Size   int64  `json:"size,omitempty"`   //文件大小（bytes）
	Date   int64  `json:"date,omitempty"`   //文件上传时间
	Status int    `json:"status,omitempty"` //1: complete, 2: incomplete。如果为2，属于incomplete的状态，那请添加个未完成的icon（未完成的文件不支持下载、打包、解压）
}

type CTFileFolderFileRecycle struct {
	Key      string `json:"key,omitempty"`      //文件ID
	Icon     string `json:"icon,omitempty"`     //文件图标
	Imgsrc   string `json:"imgsrc,omitempty"`   //视频/图片的缩略图URL
	Name     string `json:"name,omitempty"`     //文件名称
	Size     int64  `json:"size,omitempty"`     //文件大小（bytes）
	Date     int64  `json:"date,omitempty"`     //文件上传时间
	Del_time int64  `json:"del_time,omitempty"` //文件被回收站清空时间
}

type CTFileFolderFileRecycles = []CTFileFolderFileRecycle
type CTFileFolderFileDownload struct {
	Key  string `json:"key,omitempty"`  //文件ID
	Icon string `json:"icon,omitempty"` //文件图标
	Name string `json:"name,omitempty"` //文件名称
	Size int64  `json:"size,omitempty"` //文件大小（bytes）
	Path string `json:"path,omitempty"` //为对应当前文件目录的相对位置。需要自动创建文件夹，并把文件下载至对应的文件夹内
}
type CTFileFolderFileDownloads = []CTFileFolderFileDownload

type CTFileFolderFileShare struct {
	Key     string `json:"key,omitempty"`     //文件ID
	Icon    string `json:"icon,omitempty"`    //文件图标
	Name    string `json:"name,omitempty"`    //文件名称
	Size    int64  `json:"size,omitempty"`    //文件大小（bytes）
	Date    int64  `json:"date,omitempty"`    //文件上传时间
	Weblink string `json:"weblink,omitempty"` //第三方网页分享地址
	XtCode  string `json:"xtcode,omitempty"`  //小通链接地址
	Drlink  string `json:"drlink,omitempty"`  //直连分享地址
}

type CTFileFolderFileShares = []CTFileFolderFileShare

type CTFileIncome struct {
	AccountMode     int     `json:"account_mode,omitempty"`      //0,1,2,5
	AccountModeInfo string  `json:"account_mode_info,omitempty"` //	分成模式（高收益模式已开启，临时低收益模式已开启，赚钱收益功能已关闭，低收益模式已开启）
	AccountType     string  `json:"account_type,omitempty"`      //	账号类型（普通账户，问答账户）
	UserLevel       int     `json:"user_level,omitempty"`        //会员等级
	GroupType       int     `json:"qroup_type,omitempty"`        //会员类型
	TodayIncome     float64 `json:"today_income,omitempty"`      //今日收入
	TodayClicked    int     `json:"today_clicked,omitempty"`     //今日点击数
	AspireIncome    float64 `json:"aspire_income,omitempty"`     //尊享卡翻倍收入
	UnpaidIncome    float64 `json:"unpaid_income,omitempty"`     //未兑换佣金
	PaidIncome      float64 `json:"paid_income,omitempty"`       //已兑换佣金
}

type CTFileFileMeta struct {
	Key  string `json:"key,omitempty"`  //文件ID
	Icon string `json:"icon,omitempty"` //文件图标
	Name string `json:"name,omitempty"` //文件名称
	Size int64  `json:"size,omitempty"` //文件大小（bytes）
	Path string `json:"path,omitempty"` //为对应当前文件目录的相对位置。需要自动创建文件夹，并把文件下载至对应的文件夹内
}

type CTFileUploadResult struct {
	Id          int64  `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Size        int    `json:"size,omitempty"`
	Time        int    `json:"time,omitempty"`
	Userid      int    `json:"userid,omitempty"`
	FolderId    int    `json:"folderid,omitempty"`
	WorkspaceId int    `json:"workspaceid,omitempty"`
}
type CTFile struct {
	token     string
	Profile   CTFileUserProfile
	Quota     CTFileQuota
	Bandwidth CTFileBandwidth
}

func (this *CTFile) Token() string {
	return this.token
}

func (this *CTFile) LoginFromToken(token string) error {
	this.token = token

	err := this.getProfile()
	if err != nil {
		return err
	}

	err = this.getQuota()
	if err != nil {
		return err
	}

	err = this.getBandwidth()
	if err != nil {
		return err
	}

	return err
}

func cTFileHttp() *HttpRequest.Request {
	return HttpRequest.NewRequest().SetHeaders(map[string]string{
		"myapp-id":     "b81c58f3f33548d5f063abab00b63262",
		"HOST":         "rest.ctfile.com",
		"content-type": "application/json",
	})
}

func public_private(IsPublic bool) string {
	if IsPublic {
		return "public"
	} else {
		return "private"
	}
}

func cTFilehttpGet(url string, OnData func(JO gjson.Result) error) error {
	res, err := cTFileHttp().Get(url)
	if err == nil {
		var body []byte = nil
		body, err = res.Body()
		if err == nil {
			JO := gjson.Parse(string(body))
			if JO.Get("code").Int() == 200 {
				if OnData != nil {
					return OnData(JO)
				} else {
					return nil
				}
			} else {
				return fmt.Errorf(JO.Get("message").String())
			}

		}
	}

	return err
}

func cTFilehttpPost(url string, Body map[string]interface{}, OnData func(JO gjson.Result) error) error {
	res, err := cTFileHttp().Post(url, Body)
	if err == nil {
		var body []byte = nil
		body, err = res.Body()
		if err == nil {
			JO := gjson.Parse(string(body))
			if JO.Get("code").Int() == 200 {
				if OnData != nil {
					return OnData(JO)
				} else {
					return nil
				}
			} else {
				return fmt.Errorf(JO.Get("message").String())
			}

		}
	}

	return err
}

func (this *CTFile) Login(EMail, Password string) error {
	url := fmt.Sprintf(`https://rest.ctfile.com/v1/user/auth/login?email=%s&password=%s`, EMail, Password)
	return cTFilehttpGet(url, func(JO gjson.Result) error {
		this.token = JO.Get("token").String()
		err := this.getProfile()
		if err != nil {
			return err
		}

		err = this.getQuota()
		if err != nil {
			return err
		}

		err = this.getBandwidth()
		if err != nil {
			return err
		}

		return nil
	})

}

func (this *CTFile) PublicCloud() *CTFileMethods {
	return newCTFileMethods(this, true)
}

func (this *CTFile) PrivateCloud() *CTFileMethods {
	return newCTFileMethods(this, false)
}

func (this *CTFile) getProfile() error {
	url := fmt.Sprintf(`https://rest.ctfile.com/v1/user/info/profile?session=%s`, this.token)
	return cTFilehttpGet(url, func(JO gjson.Result) error {
		this.Profile = CTFileUserProfile{
			User_id:      int(JO.Get("userid").Int()),
			User_name:    JO.Get("username").String(),
			Nick_name:    JO.Get("nick_name").String(),
			Group_type:   int(JO.Get("group_type").Int()),
			Group_name:   JO.Get("group_name").String(),
			Has_avatar:   int(JO.Get("has_avatar").Int()),
			Reg_time:     JO.Get("reg_time").Int(),
			Is_vip:       JO.Get("is_vip").Bool(),
			Is_realname:  JO.Get("is_realname").Bool(),
			Avatar_url:   JO.Get("avatar_url").String(),
			Max_filesize: JO.Get("max_filesize").Int(),
		}
		return nil
	})
}

func (this *CTFile) getQuota() error {
	url := fmt.Sprintf(`https://rest.ctfile.com/v1/user/info/quota?session=%s`, this.token)
	return cTFilehttpGet(url, func(JO gjson.Result) error {
		this.Quota = CTFileQuota{
			Max_storage:         JO.Get("max_storage").Int(),
			Max_private_storage: JO.Get("max_private_storage").Int(),
			Space_used:          JO.Get("space_used").Int(),
			Private_space_used:  JO.Get("private_space_used").Int(),
			Total_files:         int(JO.Get("total_files").Int()),
			Total_private_files: int(JO.Get("total_private_files").Int()),
		}
		return nil
	})
}

func (this *CTFile) getBandwidth() error {
	url := fmt.Sprintf(`https://rest.ctfile.com/v1/user/info/bandwidth?session=%s`, this.token)
	return cTFilehttpGet(url, func(JO gjson.Result) error {
		this.Bandwidth = CTFileBandwidth{
			Bandwith_total:     JO.Get("bandwith_total").Int(),
			Bandwith_remaining: JO.Get("bandwith_remaining").Int(),
			Bandwith_used:      JO.Get("bandwith_used").Int(),
			Max_yun:            JO.Get("max_yun").Int(),
		}
		return nil
	})
}

func (this *CTFile) folderCreate(IsPublic bool, Folder_id, Name, Description string, Is_Hidden int) (map[string]string, error) {
	result := make(map[string]string)

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/folder/create`, public_private(IsPublic)), map[string]interface{}{
		"session":     this.token,
		"name":        Name,
		"description": Description,
		"is_hidden":   Is_Hidden,
		"folder_id":   Folder_id,
	}, func(JO gjson.Result) error {
		result["folder_id"] = JO.Get("folder_id").String()
		result["folder_path"] = JO.Get("folder_path").String()
		return nil
	})

	return result, err
}

func (this *CTFile) folderList(IsPublic bool, Folder_id string) (CTFileFolders, error) {
	var result CTFileFolders
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/folder/list`, public_private(IsPublic)), map[string]interface{}{
		"folder_id": Folder_id,
		"session":   this.token,
	}, func(JO gjson.Result) error {
		JA := JO.Get("results").Array()
		if len(JA) > 0 {
			for i := 0; i < len(JA); i++ {
				result = append(result, CTFileFolder{
					Key:  JA[i].Get("key").String(),
					Icon: JA[i].Get("icon").String(),
					Name: JA[i].Get("name").String(),
					Date: JA[i].Get("date").Int(),
				})
			}
		}
		return nil
	})
	return result, err

}

func (this *CTFile) folderMeta(IsPublic bool, Folder_id string) (CTFileFolderMeta, error) {
	var result CTFileFolderMeta

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/folder/meta`, public_private(IsPublic)), map[string]interface{}{
		"folder_id": Folder_id,
		"session":   this.token,
	},
		func(JO gjson.Result) error {
			result = CTFileFolderMeta{
				Key:       JO.Get("key").String(),
				Icon:      JO.Get("icon").String(),
				Name:      JO.Get("name").String(),
				Is_hidden: int(JO.Get("is_hidden").Int()),
				Path:      JO.Get("path").String(),
			}
			return nil
		})

	return result, err
}

func (this *CTFile) folderModifyMeta(IsPublic bool, Folder_id, Name, Description string, Is_Hidden int) (map[string]string, error) {
	data := map[string]interface{}{
		"folder_id": Folder_id,
		"session":   this.token,
		"is_hidden": Is_Hidden,
	}

	result := make(map[string]string)

	if Description != "" {
		data["description"] = Description
	}

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/folder/modify_meta`, public_private(IsPublic)), data,
		func(JO gjson.Result) error {
			result["folder_id"] = JO.Get("folder_id").String()
			result["folder_path"] = JO.Get("folder_path").String()
			return nil
		})

	return result, err
}

func (this *CTFile) fileList(IsPublic bool, Folder_id string, Start, Reload int, Orderby, Filter, Keyword string) (CTFileFolderFiles, error) {
	var result CTFileFolderFiles
	data := map[string]interface{}{
		"folder_id": Folder_id,
		"session":   this.token,
	}

	if Start > 0 {
		data["start"] = Start
	}

	if Reload > 0 {
		data["reload"] = Reload
	}

	if Orderby != "" {
		data["orderby"] = Orderby
	}

	if Filter != "" {
		data["filter"] = Filter
	}

	if Keyword != "" {
		data["keyword"] = Keyword
	}

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/list`, public_private(IsPublic)), data,
		func(JO gjson.Result) error {
			JA := JO.Get("results").Array()
			if len(JA) > 0 {
				for i := 0; i < len(JA); i++ {
					result = append(result, CTFileFolderFile{
						Key:    JA[i].Get("key").String(),
						Icon:   JA[i].Get("icon").String(),
						Name:   JA[i].Get("name").String(),
						Date:   JA[i].Get("date").Int(),
						Imgsrc: JA[i].Get("imgsrc").String(),
						Size:   JA[i].Get("size").Int(),
						Status: int(JA[i].Get("status").Int()),
					})
				}
			}

			return nil
		})

	return result, err
}

func (this *CTFile) fileMeta(IsPublic bool, file_id string) (CTFileFileMeta, error) {
	Data := CTFileFileMeta{}
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/meta`, public_private(IsPublic)),
		map[string]interface{}{"session": this.token,
			"file_id": file_id},
		func(JO gjson.Result) error {
			if JO.Get("code").Int() == 200 {
				Data = CTFileFileMeta{
					Key:  JO.Get("key").String(),
					Icon: JO.Get("icon").String(),
					Name: JO.Get("name").String(),
					Size: JO.Get("size").Int(),
					Path: JO.Get("path").String(),
				}

				return nil
			}

			return fmt.Errorf(JO.Get("message").String())
		})
	return Data, err
}

func (this *CTFile) fileIdsList(IsPublic bool, Ids []string) (CTFileFolderFiles, error) {
	var result CTFileFolderFiles

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/ids_list`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, func(JO gjson.Result) error {
		JA := JO.Get("results").Array()
		if len(JA) > 0 {
			for i := 0; i < len(JA); i++ {
				result = append(result, CTFileFolderFile{
					Key:    JA[i].Get("key").String(),
					Icon:   JA[i].Get("icon").String(),
					Name:   JA[i].Get("name").String(),
					Date:   JA[i].Get("date").Int(),
					Imgsrc: JA[i].Get("imgsrc").String(),
					Size:   JA[i].Get("size").Int(),
					Status: int(JA[i].Get("status").Int()),
				})
			}
		}

		return nil
	})

	return result, err
}

func (this *CTFile) fileRecycle(IsPublic bool, Start, Reload int) (CTFileFolderFileRecycles, error) {
	var result CTFileFolderFileRecycles
	data := map[string]interface{}{
		"session": this.token,
	}

	if Start > 0 {
		data["start"] = Start
	}

	if Reload > 0 {
		data["reload"] = Reload
	}

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/recycle`, public_private(IsPublic)), data,
		func(JO gjson.Result) error {
			JA := JO.Get("results").Array()
			if len(JA) > 0 {
				for i := 0; i < len(JA); i++ {
					result = append(result, CTFileFolderFileRecycle{
						Key:      JA[i].Get("key").String(),
						Icon:     JA[i].Get("icon").String(),
						Name:     JA[i].Get("name").String(),
						Date:     JA[i].Get("date").Int(),
						Imgsrc:   JA[i].Get("imgsrc").String(),
						Size:     JA[i].Get("size").Int(),
						Del_time: JA[i].Get("del_time").Int(),
					})
				}
			}

			return nil
		})

	return result, err
}

func (this *CTFile) fileRecycle_empty(IsPublic bool, Ids []string) error {
	return cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/ids_list`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, nil)
}

func (this *CTFile) fileRecycle_empty_all(IsPublic bool) error {
	return cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/recycle_empty_all`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
	}, nil)
}

func (this *CTFile) fileDownload(IsPublic bool, Ids []string) (CTFileFolderFileDownloads, error) {
	var result CTFileFolderFileDownloads

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/download`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, func(JO gjson.Result) error {
		JA := JO.Get("results").Array()
		if len(JA) > 0 {
			for i := 0; i < len(JA); i++ {
				result = append(result, CTFileFolderFileDownload{
					Key:  JA[i].Get("key").String(),
					Icon: JA[i].Get("icon").String(),
					Name: JA[i].Get("name").String(),
					Size: JA[i].Get("size").Int(),
					Path: JO.Get("path").String(),
				})
			}
		}

		return nil
	})

	return result, err
}

func (this *CTFile) fileFetch_urlb(IsPublic bool, File_id string) (string, error) {
	url := ""
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/fetch_url`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"file_id": File_id,
	}, func(JO gjson.Result) error {
		url = JO.Get("download_url").String()

		return nil
	})

	return url, err
}

func (this *CTFile) fileShare(IsPublic bool, Ids []string) (CTFileFolderFileShares, error) {
	var result CTFileFolderFileShares

	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/share`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, func(JO gjson.Result) error {
		/*
			{
			  "code": 200,
			  "results": [
			    {
			      "key": "f478659195",
			      "icon": "mp4",
			      "name": "Im颖萱[小记-1]Rihanna- S&M.mp4",
			      "weblink": "http://ct.icy6.com/f/18943335-478659195-627e26",
			      "xtcode": "xtc18943335-f478659195-7256b4-0",
			      "drlink": "https://drfs.ctcontents.com/file/18943335/478659195/0d8eac/%E5%8E%86%E5%8F%B2%E6%96%87%E6%A1%A320210207%E5%89%8D%E7%9A%84/Im%E9%A2%96%E8%90%B1%E5%B0%8F%E8%AE%B0/Im%E9%A2%96%E8%90%B1%5B%E5%B0%8F%E8%AE%B0-1%5DRihanna-%20S%26M.mp4",
			      "size": null,
			      "date": null
			    }
			  ]
			}		*/
		JA := JO.Get("results").Array()
		if len(JA) > 0 {
			for i := 0; i < len(JA); i++ {
				result = append(result, CTFileFolderFileShare{
					Key:     JA[i].Get("key").String(),
					Icon:    JA[i].Get("icon").String(),
					Name:    JA[i].Get("name").String(),
					Size:    JA[i].Get("size").Int(),
					Date:    JA[i].Get("date").Int(),
					Weblink: JA[i].Get("weblink").String(),
					XtCode:  JA[i].Get("xtcode").String(),
					Drlink:  JA[i].Get("drlink").String(),
				})
			}
		}

		return nil
	})

	return result, err
}

func (this *CTFile) fileMove(IsPublic bool, Folder_id string, Ids []string) error {
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/move`, public_private(IsPublic)), map[string]interface{}{
		"session":   this.token,
		"ids":       Ids,
		"folder_id": Folder_id,
	}, nil)

	return err
}

func (this *CTFile) fileDelete(IsPublic bool, Ids []string) error {
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/delete`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, nil)

	return err
}

func (this *CTFile) fileSave(IsPublic bool, Ids []string) error {
	err := cTFilehttpPost(fmt.Sprintf(`https://rest.ctfile.com/v1/%s/file/save`, public_private(IsPublic)), map[string]interface{}{
		"session": this.token,
		"ids":     Ids,
	}, nil)

	return err
}

func (this *CTFile) Income() (CTFileIncome, error) {
	Data := CTFileIncome{}
	err := cTFilehttpPost(`https://rest.ctfile.com/v1/union/info/income`,
		map[string]interface{}{"session": this.token},
		func(JO gjson.Result) error {
			if JO.Get("code").Int() == 200 {
				Data.AccountMode = int(JO.Get("account_mode").Int())
				Data.AccountType = JO.Get("account_type").String()
				Data.AccountModeInfo = JO.Get("account_mode_info").String()
				Data.UserLevel = int(JO.Get("user_level").Int())
				Data.GroupType = int(JO.Get("group_type").Int())
				Data.TodayIncome = JO.Get("today_income").Float()
				Data.TodayClicked = int(JO.Get("today_clicked").Int())
				Data.AspireIncome = JO.Get("aspire_income").Float()
				Data.UnpaidIncome = JO.Get("unpaid_income").Float()
				Data.PaidIncome = JO.Get("paid_income").Float()
			} else {
				return fmt.Errorf(JO.Get("message").String())
			}

			return nil
		})

	return Data, err
}

type CTFileMethods struct {
	isPublic bool
	ctfile   *CTFile
}

func newCTFileMethods(ct *CTFile, isPublic bool) *CTFileMethods {
	return &CTFileMethods{
		isPublic: isPublic,
		ctfile:   ct,
	}
}

func (this *CTFileMethods) FolderCreate(Folder_id, Name, Description string, Is_Hidden int) (map[string]string, error) {
	return this.ctfile.folderCreate(this.isPublic, Folder_id, Name, Description, Is_Hidden)
}

func (this *CTFileMethods) FolderMeta(Folder_id string) (CTFileFolderMeta, error) {
	return this.ctfile.folderMeta(this.isPublic, Folder_id)
}

func (this *CTFileMethods) FolderList(Folder_id string) (CTFileFolders, error) {
	return this.ctfile.folderList(this.isPublic, Folder_id)
}

func (this *CTFileMethods) FolderModifyMeta(Folder_id, Name, Description string, Is_Hidden int) (map[string]string, error) {
	return this.ctfile.folderModifyMeta(this.isPublic, Folder_id, Name, Description, Is_Hidden)
}

func (this *CTFileMethods) FileList(Folder_id string, Start, Reload int, Orderby, Filter, Keyword string) (CTFileFolderFiles, error) {
	return this.ctfile.fileList(this.isPublic, Folder_id, Start, Reload, Orderby, Filter, Keyword)
}

func (this *CTFileMethods) FileIdsList(Ids []string) (CTFileFolderFiles, error) {
	return this.ctfile.fileIdsList(this.isPublic, Ids)
}

func (this *CTFileMethods) FileRecycle(Start, Reload int) (CTFileFolderFileRecycles, error) {
	return this.ctfile.fileRecycle(this.isPublic, Start, Reload)
}

func (this *CTFileMethods) FileRecycleEmpty(Ids []string) error {
	return this.ctfile.fileRecycle_empty(this.isPublic, Ids)
}

func (this *CTFileMethods) FileRecycleEmptyAll() error {
	return this.ctfile.fileRecycle_empty_all(this.isPublic)
}

func (this *CTFileMethods) FileDownload(Ids []string) (CTFileFolderFileDownloads, error) {
	return this.ctfile.fileDownload(this.isPublic, Ids)
}

func (this *CTFileMethods) FileFetchUrlb(File_id string) (string, error) {
	return this.ctfile.fileFetch_urlb(this.isPublic, File_id)
}

func (this *CTFileMethods) FileShare(Ids []string) (CTFileFolderFileShares, error) {
	return this.ctfile.fileShare(this.isPublic, Ids)
}

func (this *CTFileMethods) FileMove(Folder_id string, Ids []string) error {
	return this.ctfile.fileMove(this.isPublic, Folder_id, Ids)
}

func (this *CTFileMethods) FileDelete(Ids []string) error {
	return this.ctfile.fileDelete(this.isPublic, Ids)
}

func (this *CTFileMethods) FileSave(Ids []string) error {
	return this.ctfile.fileSave(this.isPublic, Ids)
}

func (this *CTFileMethods) FileMeta(file_id string) (CTFileFileMeta, error) {
	return this.ctfile.fileMeta(this.isPublic, file_id)
}
