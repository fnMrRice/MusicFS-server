package playlists

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func (s SourceRef) Key() string {
	if s.TrackID != nil {
		if s.ForcedSourceID != nil {
			return "track:" + *s.TrackID + "\x00forced:" + *s.ForcedSourceID
		}
		return "track:" + *s.TrackID
	}
	if s.SourceTrackID != nil {
		return "local:" + *s.SourceTrackID
	}
	if s.RemoteSourceID != nil {
		return "remote:" + *s.RemoteSourceID
	}
	return ""
}
func (s SourceRef) Validate() error {
	if s.TrackID != nil {
		if !ValidID(*s.TrackID) || s.SourceTrackID != nil || s.RemoteSourceID != nil ||
			s.ForcedSourceID != nil && !ValidID(*s.ForcedSourceID) {
			return Invalid()
		}
		return nil
	}
	if s.ForcedSourceID != nil {
		return Invalid()
	}
	if (s.SourceTrackID == nil) == (s.RemoteSourceID == nil) {
		return Invalid()
	}
	if s.SourceTrackID != nil && !ValidID(*s.SourceTrackID) || s.RemoteSourceID != nil && !ValidID(*s.RemoteSourceID) {
		return Invalid()
	}
	return nil
}
func PlaylistName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 256 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", Invalid()
	}
	return name, nil
}
func ValidateBindings(bindings []PlaylistBinding) error {
	if len(bindings) > MaxBindings {
		return Invalid()
	}
	seen := map[string]bool{}
	entries := map[string]bool{}
	count := 0
	for _, b := range bindings {
		if b.ID != "" {
			if !ValidID(b.ID) || seen[b.ID] {
				return Invalid()
			}
			seen[b.ID] = true
		}
		switch b.Kind {
		case "local":
			if b.TargetID != nil {
				return Invalid()
			}
			for _, e := range b.Entries {
				count++
				if count > MaxEntries {
					return Invalid()
				}
				if e.ID != "" {
					if !ValidID(e.ID) || entries[e.ID] {
						return Invalid()
					}
					entries[e.ID] = true
				}
				if e.Source.ForcedSourceID != nil || !e.AddedFrom.Valid() {
					return Invalid()
				}
				if err := e.Source.Validate(); err != nil {
					return err
				}
			}
		case "remote", "playlist":
			if b.TargetID == nil || !ValidID(*b.TargetID) || len(b.Entries) != 0 {
				return Invalid()
			}
		default:
			return Invalid()
		}
	}
	return nil
}
func (r HideRequest) Validate() error {
	if r.ExpectedRevision < 0 {
		return Invalid()
	}
	if err := r.Source.Validate(); err != nil {
		return err
	}
	if len(r.BindingPath) > MaxGraphDepth {
		return Invalid()
	}
	for _, id := range r.BindingPath {
		if !ValidID(id) {
			return Invalid()
		}
	}
	switch r.Scope {
	case "allSources":
		if len(r.BindingPath) != 0 || r.EntryID != nil {
			return Invalid()
		}
	case "binding":
		if len(r.BindingPath) == 0 || r.EntryID != nil {
			return Invalid()
		}
	case "entry":
		if len(r.BindingPath) == 0 || r.EntryID == nil || !ValidID(*r.EntryID) {
			return Invalid()
		}
	default:
		return Invalid()
	}
	return nil
}
func AggregateSnapshotPage(s AggregateSnapshot, offset, limit int) (AggregatePage, error) {
	return aggregateSnapshotPage(s, offset, limit, false)
}

// 加入顺序是快照内所有聚合位置的排列，不能指向其他修订的成员。
func (s AggregateSnapshot) ValidAddedOrder() bool {
	if len(s.AddedOrder) != len(s.Entries) {
		return false
	}
	seen := make([]bool, len(s.Entries))
	for _, i := range s.AddedOrder {
		if i < 0 || i >= len(seen) || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

func aggregateSnapshotPage(s AggregateSnapshot, offset, limit int, newest bool) (AggregatePage, error) {
	if offset < 0 || offset > len(s.Entries) || limit < 1 || limit > MaxPageSize || (newest && !s.ValidAddedOrder()) {
		return AggregatePage{}, Invalid()
	}
	p := AggregatePage{PlaylistID: s.PlaylistID, Revision: s.Revision, RuleRevision: s.RuleRevision, HideRevision: s.HideRevision, MatchingRevision: s.MatchingRevision, Items: []AggregateEntry{}, NeedsConfirmation: append([]string{}, s.NeedsConfirmation...)}
	for i := range s.Entries {
		if newest {
			i = s.AddedOrder[i]
		}
		entry := s.Entries[i]
		if entry.Hidden {
			continue
		}
		if p.Total >= offset && len(p.Items) < limit {
			if newest {
				entry.Position = p.Total
			}
			p.Items = append(p.Items, entry)
		}
		p.Total++
	}
	if offset > p.Total {
		return AggregatePage{}, Invalid()
	}
	if end := offset + len(p.Items); end < p.Total {
		p.NextOffset = &end
	}
	return p, nil
}
