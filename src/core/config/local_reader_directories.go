package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fnMrRice/MusicFS-server/plugins/resource/local"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

// 本地读取器的根可以在配置页增删。实例持有配置文件的位置，每次打开时重新核对授权。
type localDirectoryAuthority struct {
	settingsDir  string
	prefix       string
	private      []string
	privateWrite []string
}

func newLocalDirectoryAuthority(c Config, prefix string) *localDirectoryAuthority {
	authority := &localDirectoryAuthority{prefix: prefix}
	if !c.ResourcePluginEnabled(local.PluginID) || !filepath.IsAbs(c.DataRoot) {
		return authority
	}
	var err error
	authority.private, err = c.privateFileScopePaths(false)
	if err != nil {
		return authority
	}
	if prefix == localReaderPrefix {
		authority.privateWrite, err = c.privateFileScopePaths(true)
		if err != nil {
			return authority
		}
	}
	authority.settingsDir = filepath.Join(c.DataRoot, "plugin-config")
	return authority
}

func readLocalFilePolicy(settingsDir string) filePolicy {
	if settingsDir == "" {
		return filePolicy{}
	}
	info, err := os.Lstat(settingsDir)
	if err != nil || !info.IsDir() {
		return filePolicy{}
	}
	id := (local.Plugin{}).Identity()
	doc, _, err := readOptions(filepath.Join(settingsDir, id.ID+".yaml"), id)
	if err != nil {
		return filePolicy{}
	}
	// readFilePolicy 会移除冲突标识并保留其他授权。
	policy, _ := readFilePolicy(doc.Preference)
	return policy
}

func (a *localDirectoryAuthority) locations() []resource.Location {
	var roots []resource.Location
	policy := readLocalFilePolicy(a.settingsDir)
	for name := range policy.read {
		if loc, ok := a.readableLocation(name, policy); ok {
			roots = append(roots, loc)
		}
	}
	slices.SortFunc(roots, func(a, b resource.Location) int { return strings.Compare(a.ID, b.ID) })
	return roots
}

// LocalReadRootIDs 供管理页展示本地读取器当前可用于读取的根标识。
func (c Config) LocalReadRootIDs() []string {
	roots := newLocalDirectoryAuthority(c, localReaderPrefix).locations()
	ids := make([]string, 0, len(roots))
	for _, root := range roots {
		ids = append(ids, root.ID)
	}
	return ids
}

func (a *localDirectoryAuthority) location(id string) (resource.Location, bool) {
	return a.readableLocation(id, readLocalFilePolicy(a.settingsDir))
}

func (a *localDirectoryAuthority) readableLocation(id string, policy filePolicy) (resource.Location, bool) {
	path, ok := policy.read[id]
	if !ok || !outsidePrivatePaths(path, a.private) {
		return resource.Location{}, false
	}
	return resource.Location{ID: id, Protocol: "file", Root: path}, true
}

func (a *localDirectoryAuthority) opener(b DirectoryBinding, writing bool) func() (*os.Root, error) {
	return func() (*os.Root, error) {
		policy := readLocalFilePolicy(a.settingsDir)
		loc, ok := a.readableLocation(b.Location.ID, policy)
		if !ok || loc.Root != b.Location.Root {
			return nil, domain.Fail("ACCESS_DENIED", "The local file reader no longer grants this directory")
		}
		if !writing {
			return local.OpenReadDirectory(loc.Root, b.Subdirectory)
		}
		for _, writeRoot := range policy.write {
			if !outsidePrivatePaths(writeRoot, a.privateWrite) {
				continue
			}
			if handle, err := local.OpenWriteDirectory(writeRoot, b.Path); err == nil {
				return handle, nil
			}
		}
		return nil, domain.Fail("ACCESS_DENIED", "The local file reader does not grant write access to this directory")
	}
}
