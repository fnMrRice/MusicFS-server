package pluginproto

// 每次只交换一个有界文件，路径为逻辑根内的相对路径。
const MaxFileBytes = 256 << 10

type FileRequest struct {
	RootID string `json:"rootId"`
	Path   string `json:"path"`
}
type FileWriteRequest struct {
	FileRequest
	Data []byte `json:"data"`
}
type FileListRequest struct {
	FileRequest
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}
type FileData struct {
	Data []byte `json:"data"`
}
type FilePage struct {
	Names []string `json:"names"`
	Next  *int     `json:"next,omitempty"`
}
