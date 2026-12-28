package workpackages

import (
	"path"
	"strings"

	"github.com/fnMrRice/MusicFS-server/sdk/contenttype"
	"github.com/fnMrRice/MusicFS-server/src/library/works"
)

// 碟号取自音源原始路径。编辑碟号或移动曲目不会改变它绑定的音频文件。
type discFile struct {
	disc int
	name string
}

func sourceKey(name string) discFile {
	return discFile{disc: discNumber(name), name: editionKey(name)}
}

// 同碟同名文件可有多种编码。同一编码出现多次时留空，防止把一个副本的资料套给另一个副本。
type cdVersions map[discFile]map[string]string

func (v cdVersions) add(key discFile, name string) {
	if v[key] == nil {
		v[key] = map[string]string{}
	}
	format := strings.ToLower(path.Ext(name))
	switch format {
	case ".wave":
		format = ".wav"
	case ".aif":
		format = ".aiff"
	}
	if _, exists := v[key][format]; exists {
		name = ""
	}
	v[key][format] = name
}

func (v cdVersions) first(key discFile) string {
	var first string
	for _, name := range v[key] {
		if name != "" && (first == "" || contenttype.CompareNames(name, first) < 0) {
			first = name
		}
	}
	return first
}

type cdSources struct {
	exact    map[string]*works.DiscTrack
	versions map[discFile]*works.DiscTrack
}

func confirmedSources(work works.Work) cdSources {
	result := cdSources{}
	if work.ContentType != "cd_album" || len(work.Discs) == 0 {
		return result
	}
	result.exact = make(map[string]*works.DiscTrack)
	result.versions = make(map[discFile]*works.DiscTrack)
	for _, disc := range work.Discs {
		for i := range disc.Tracks {
			t := &disc.Tracks[i]
			if t.Source == "" {
				continue
			}
			result.exact[t.Source] = t
			key := sourceKey(t.Source)
			// 同一首的不同编码若被独立编辑，第三种编码没有唯一归属。
			if _, exists := result.versions[key]; exists {
				result.versions[key] = nil
			} else {
				result.versions[key] = t
			}
		}
	}
	return result
}

func (s cdSources) bindings(pkg Package) map[string]*works.DiscTrack {
	if pkg.Kind != "cd_dump" || len(s.exact) == 0 {
		return nil
	}
	matches := make(map[string]*works.DiscTrack)
	versions := cdVersions{}
	for _, node := range pkg.Nodes {
		if node.Kind != "audio" {
			continue
		}
		if track := s.exact[node.Path]; track != nil {
			matches[node.Path] = track
		}
		key := sourceKey(node.Path)
		if s.versions[key] != nil {
			versions.add(key, node.Path)
		}
	}
	for key, formats := range versions {
		for _, name := range formats {
			if name != "" {
				matches[name] = s.versions[key]
			}
		}
	}
	return matches
}

// 仅修改本次导入的观察或响应副本。资料编辑不回写文件或直接修改共享曲库。
func discMetadata(track *works.DiscTrack) (*string, []string) {
	value := track.Title
	if track.Composer == "" {
		return &value, nil
	}
	return &value, []string{track.Composer}
}
