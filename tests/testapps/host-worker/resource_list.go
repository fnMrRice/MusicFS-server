package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/fnMrRice/MusicFS-server/sdk/pluginproto"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

func listFixture(ctx context.Context, peer *pluginproto.Peer, dir string, scan pluginproto.ScanRequest) error {
	data, err := os.ReadFile(filepath.Join(dir, "list.json"))
	if err != nil {
		return err
	}
	var req pluginproto.ResourceListRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return err
	}
	if req.GrantID == "" {
		req.GrantID = scan.GrantID
	}
	if req.RootID == "" {
		req.RootID = scan.RootID
	}
	var pages []resource.Page
	for {
		page, err := peer.ListResources(ctx, req)
		if err != nil {
			return err
		}
		pages = append(pages, page)
		if page.NextOffset == nil {
			break
		}
		if *page.NextOffset <= req.Offset {
			return pluginproto.Failure("PROTOCOL_MISMATCH", "Resource list did not advance")
		}
		req.Offset = *page.NextOffset
	}
	data, err = json.Marshal(struct {
		Grant string
		Pages []resource.Page
	}{scan.GrantID, pages})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "listed.json"), data, 0600)
}
