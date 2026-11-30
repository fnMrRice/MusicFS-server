// Package nas 为来源提供只读的 SMB 和 NFS 资源。
package nas

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "musicfs.resource.nas", Name: "NAS文件读取", Protocols: []string{"smb", "nfs"}}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (Plugin) ValidateLocation(loc resource.Location) error {
	if loc.Host == "" || len(loc.Host) > 253 || strings.ContainsAny(loc.Host, "/\\?#@") || strings.IndexFunc(loc.Host, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 || strings.Contains(loc.Host, ":") && net.ParseIP(loc.Host) == nil || loc.Port < 0 || loc.Port > 65535 {
		return errors.New("invalid NAS endpoint")
	}
	switch loc.Protocol {
	case "smb":
		if !resource.ValidPath(loc.Root) || strings.Contains(loc.Root, "/") || loc.Root == "." || loc.PasswordEnv != "" && !envName.MatchString(loc.PasswordEnv) || loc.UID != 0 || loc.GID != 0 {
			return errors.New("invalid SMB share or credentials")
		}
	case "nfs":
		if !strings.HasPrefix(loc.Root, "/") || len(loc.Root) > 1024 || path.Clean(loc.Root) != loc.Root || loc.Root != "/" && !resource.ValidPath(loc.Root[1:]) || loc.Username != "" || loc.PasswordEnv != "" || loc.Domain != "" {
			return errors.New("invalid NFS export or credentials")
		}
	default:
		return fs.ErrInvalid
	}
	return nil
}

func (p Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.ValidateLocation(loc); err != nil {
		return nil, fs.ErrInvalid
	}
	if !resource.ValidPath(subdir) {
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
