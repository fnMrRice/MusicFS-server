// Package nas 为来源提供只读的 SMB 和 NFS 资源。
package nas

import (
	"context"
	"io/fs"
	"net"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "musicfs.resource.nas", Name: "NAS文件读取", Protocols: []string{"smb", "nfs"}}
}

func (Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if loc.Host == "" || strings.ContainsAny(loc.Host, "/\\?#@") || strings.IndexFunc(loc.Host, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 || strings.Contains(loc.Host, ":") && net.ParseIP(loc.Host) == nil || loc.Port < 0 || loc.Port > 65535 || !resource.ValidPath(subdir) {
		return nil, fs.ErrInvalid
	}
	switch loc.Protocol {
	case "smb":
		return openSMB(ctx, loc, subdir)
	case "nfs":
		return openNFS(ctx, loc, subdir)
	default:
		return nil, fs.ErrInvalid
	}
}
