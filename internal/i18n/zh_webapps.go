package i18n

// Chinese for importing a folder into an embedded app.
func init() {
	Add(map[string]string{
		"The import token can't have spaces or special characters":         "导入令牌不能有空格或特殊字符",
		"The app's token or the user isn't accepted":                       "应用的令牌或用户不被接受",
		"Can't check the permission right now":                             "暂时无法检查权限",
		"The folder doesn't exist":                                         "文件夹不存在",
		"This user has no personal folder that can be used right now":      "这个用户现在没有可用的个人文件夹",
		"This app isn't set up":                                            "还没有设置这个应用",
		"This app can't import from the NAS yet":                           "这个应用还不能从 NAS 导入",
		"This folder is already being imported":                            "这个文件夹正在导入",
		"Import %s into %s":                                                "将“%s”导入 %s",
		"%s / %s files":                                                    "%s / %s 个文件",
		"Waiting for another import to finish":                             "等待其他导入完成",
		"%d imported":                                                      "已导入 %d 个",
		"%d already in the library":                                        "%d 个已在图库中",
		"%d skipped":                                                       "跳过 %d 个",
		"%d failed":                                                        "%d 个失败",
		"unopened folders: %d":                                             "打不开的文件夹：%d",
		"No photos or videos in this folder":                               "这个文件夹里没有照片或视频",
		"None of the files could be imported":                              "所有文件都没能导入",
		"The app has no storage space left":                                "应用的存储空间已满",
		"The app keeps reporting a problem. Try again later":               "应用一直出错，请稍后再试",
		"Import the folder again to retry the rest":                        "再次导入这个文件夹即可重试其余文件",
		"YesNAS was restarted midway. Import the folder again to continue": "YesNAS 中途重启了，再次导入这个文件夹即可继续",
		"The app refused the import. Open the app once with this account and check its import token": "应用拒绝了导入，请先用这个账户打开一次应用，并检查导入令牌",
		"Already installed":                 "已经安装了",
		"No such app":                       "没有这个应用",
		"Couldn't reach the release center": "连不上发布中心",
	})
}
