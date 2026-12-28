package pluginproto

import "github.com/fnMrRice/MusicFS-server/sdk/online"

type OnlineCommentQuery struct {
	Context Context `json:"context"`
	online.CommentQuery
}

type OnlineCommentPost struct {
	Context Context `json:"context"`
	online.CommentPost
}
