package pluginproto

import (
	"context"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

// ResourceListRequest 使用当前 provider.scan 提供的授权，在所选根内枚举直接子项。
type ResourceListRequest struct {
	GrantID string `json:"grantId"`
	RootID  string `json:"rootId"`
	Path    string `json:"path"`
	Kind    string `json:"kind,omitempty"`
	Offset  int    `json:"offset,omitempty"`
	Limit   int    `json:"limit"`
}

func (r ResourceListRequest) Validate() error {
	if r.GrantID == "" || !scanLabel(r.RootID) || len(r.Path) > 4096 || !resource.ValidPath(r.Path) ||
		!resource.ValidKind(r.Kind) || r.Offset < 0 || r.Offset > resource.MaxListOffset || r.Limit < 1 || r.Limit > resource.MaxListLimit {
		return Failure("INVALID_ARGUMENT", "Invalid resource list request")
	}
	return nil
}

// ListResources 只返回文件名、类型及可用的文件大小。翻页时沿用请求范围和返回的偏移量。
func (p *Peer) ListResources(ctx context.Context, request ResourceListRequest) (resource.Page, error) {
	var page resource.Page
	if err := request.Validate(); err != nil {
		return page, err
	}
	err := p.Call(ctx, "host.resource.list", request, &page)
	return page, err
}
