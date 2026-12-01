package sqlite

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/fnMrRice/MusicFS-server/sdk/audiotypes"
	"github.com/fnMrRice/MusicFS-server/src/library/playlists"
)

type playlistSyncTarget struct {
	id       int64
	instance string
	plugin   string
}

type playlistVersion struct {
	instance, plugin, external, track string
	addedFrom                         *playlists.AddedFrom
	Title                             string   `json:"title"`
	Composers                         []string `json:"composers,omitempty"`
	Album                             string   `json:"album,omitempty"`
	AlbumNames                        []string `json:"albumNames,omitempty"`
}

func readPlaylistVersion(rows *sql.Rows, extra ...any) (playlistVersion, error) {
	var v playlistVersion
	var raw []byte
	fields := []any{&v.instance, &v.plugin, &v.external, &v.track, &raw}
	if err := rows.Scan(append(fields, extra...)...); err != nil {
		return v, err
	}
	err := json.Unmarshal(raw, &v)
	return v, err
}

func (link playlistSyncTarget) accepts(v playlistVersion) bool {
	return v.instance == link.instance || link.plugin != "" && v.plugin == link.plugin
}

// 专辑名逐项比较，保留名称中属于标题的分隔符。
func (v playlistVersion) albums() map[string]bool {
	names := map[string]bool{}
	for _, name := range append(slices.Clone(v.AlbumNames), v.Album) {
		if key := audiotypes.NormalizeMatchName(name); key != "" {
			names[key] = true
		}
	}
	return names
}

func sharesName(left, right map[string]bool) bool {
	for name := range left {
		if right[name] {
			return true
		}
	}
	return false
}

// 只取本次待匹配歌名对应的在线曲目，批量添加共用一次索引查询。
func playlistVersionCandidates(ctx context.Context, tx *sql.Tx, owner string, links []playlistSyncTarget, inputs []playlistVersion) (map[string][]playlistVersion, error) {
	titles := map[string]bool{}
	for _, v := range inputs {
		if v.Title != "" && len(v.Composers) != 0 && len(v.albums()) != 0 &&
			slices.ContainsFunc(links, func(link playlistSyncTarget) bool { return !link.accepts(v) }) {
			titles[v.Title] = true
		}
	}
	byTitle := map[string][]playlistVersion{}
	if len(titles) == 0 {
		return byTitle, nil
	}
	names := make([]string, 0, len(titles))
	for name := range titles {
		names = append(names, name)
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	err = musicRows(ctx, tx, `SELECT t.provider,coalesce(s.plugin_id,''),t.external_id,s.track_id,t.document,n.value
		FROM json_each(?) n JOIN tracks t ON lower(trim(json_extract(t.document,'$.title')))=lower(trim(n.value))
		JOIN music_sources s ON s.owner=t.owner AND s.id=t.id
		WHERE t.owner=? AND t.ignored=0 AND t.root_id='online-audio' AND t.path=''
		AND json_extract(t.document,'$.availability')<>'missing'`, func(rows *sql.Rows) error {
		var title string
		v, err := readPlaylistVersion(rows, &title)
		if err == nil {
			byTitle[title] = append(byTitle[title], v)
		}
		return err
	}, string(raw), owner)
	return byTitle, err
}

func (link playlistSyncTarget) match(input playlistVersion, candidates []playlistVersion) (string, *playlists.ComposerMatch) {
	if link.accepts(input) {
		return input.external, nil
	}
	composers, albums := audiotypes.TrackCreditNames(input.Composers), input.albums()
	if len(composers) == 0 || len(albums) == 0 {
		return "", nil
	}
	var eligible []playlistVersion
	for _, v := range candidates {
		if link.accepts(v) && sharesName(albums, v.albums()) {
			eligible = append(eligible, v)
		}
	}
	// 均匹配时优先同一曲库录音、同一来源实例；最后以平台编号稳定决胜。
	slices.SortFunc(eligible, func(a, b playlistVersion) int {
		if (a.track == input.track) != (b.track == input.track) {
			if a.track == input.track {
				return -1
			}
			return 1
		}
		if (a.instance == link.instance) != (b.instance == link.instance) {
			if a.instance == link.instance {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.external, b.external)
	})
	// 只有曲名和专辑已核对、而平台作曲署名缺失的候选才需要后台补查。
	var unknown []string
	known := map[string]bool{}
	for _, v := range eligible {
		credits := audiotypes.TrackCreditNames(v.Composers)
		if len(credits) > 0 {
			if sharesName(composers, credits) {
				return v.external, nil
			}
			known[v.external] = true
		} else if !slices.Contains(unknown, v.external) {
			unknown = append(unknown, v.external)
		}
	}
	unknown = slices.DeleteFunc(unknown, func(id string) bool { return known[id] })
	if len(unknown) == 0 {
		return "", nil
	}
	return "", &playlists.ComposerMatch{Composers: input.Composers, TrackIDs: unknown}
}

func enqueuePlaylistVersions(ctx context.Context, tx *sql.Tx, owner string, links []playlistSyncTarget, inputs []playlistVersion) error {
	candidates, err := playlistVersionCandidates(ctx, tx, owner, links, inputs)
	if err != nil {
		return err
	}
	var rows [][]any
	for _, input := range inputs {
		for _, link := range links {
			id, match := link.match(input, candidates[input.Title])
			var evidence *string
			if match != nil {
				raw, err := json.Marshal(match)
				if err != nil {
					return err
				}
				// 待核实任务按证据去重；前缀含平台曲目编号不允许的字符。
				id, evidence = fmt.Sprintf("#match-%x", sha256.Sum256(raw)), strptr(string(raw))
			}
			if id != "" {
				rows = append(rows, []any{link.id, id, evidence, input.addedFrom})
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO playlist_link_additions(link_id,track_id,composer_match,added_from)
		SELECT CAST(json_extract(value,'$[0]') AS BIGINT),json_extract(value,'$[1]'),json_extract(value,'$[2]'),json_extract(value,'$[3]')
		FROM json_each(?) WHERE true ORDER BY key ON CONFLICT(link_id,track_id) DO NOTHING`, string(raw))
	return err
}
