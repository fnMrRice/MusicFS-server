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
	settingsDir string
	private     []string
}

func newLocalDirectoryAuthority(c Config) *localDirectoryAuthority {
	authority := &localDirectoryAuthority{}
	if !c.ResourcePluginEnabled(local.PluginID) || !filepath.IsAbs(c.DataRoot) {
		return authority
	}
	private, err := c.privateFileScopePaths(false)
	if err == nil {
		authority.settingsDir = filepath.Join(c.DataRoot, "plugin-config")
		authority.private = private
	}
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
	for name, path := range readLocalFilePolicy(a.settingsDir).read {
		if outsidePrivatePaths(path, a.private) {
			roots = append(roots, resource.Location{ID: name, Protocol: "file", Root: path})
		}
	}
	slices.SortFunc(roots, func(a, b resource.Location) int { return strings.Compare(a.ID, b.ID) })
	return roots
}

func (a *localDirectoryAuthority) location(id string) (resource.Location, bool) {
	path, ok := readLocalFilePolicy(a.settingsDir).read[id]
	if !ok || !outsidePrivatePaths(path, a.private) {
		return resource.Location{}, false
	}
	return resource.Location{ID: id, Protocol: "file", Root: path}, true
}

func (i Instance) locations() []resource.Location {
	if i.localReader != nil {
		return i.localReader.locations()
	}
	return i.resourceLocations
}

func (a *localDirectoryAuthority) opener(b DirectoryBinding) func() (*os.Root, error) {
	return func() (*os.Root, error) {
		loc, ok := a.location(b.Location.ID)
		if ok && loc.Root == b.Location.Root {
			return local.OpenReadDirectory(loc.Root, b.Subdirectory)
		}
		return nil, domain.Fail("ACCESS_DENIED", "The local file reader no longer grants this directory")
	}
}
