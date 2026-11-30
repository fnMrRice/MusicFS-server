package resource

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
)

const MaxListLimit = 200
const MaxListOffset = 1000000

type Entry struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	SizeBytes *int64 `json:"sizeBytes,omitempty"`
}

type Page struct {
	Entries    []Entry `json:"entries"`
	NextOffset *int    `json:"nextOffset,omitempty"`
}

func ValidKind(kind string) bool {
	return kind == "" || kind == "all" || kind == "file" || kind == "directory"
}

// List 枚举授权目录的直接子项。分页按原始条目数计数，筛选后为空的页也可有后续页。
func List(ctx context.Context, root fs.FS, dir, kind string, offset, limit int) (Page, error) {
	page := Page{Entries: []Entry{}}
	if !ValidPath(dir) || !ValidKind(kind) || offset < 0 || offset > MaxListOffset || limit < 1 || limit > MaxListLimit {
		return page, fs.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	f, err := root.Open(dir)
	if err != nil {
		return page, err
	}
	defer f.Close()
	reader, ok := f.(fs.ReadDirFile)
	if !ok {
		return page, fs.ErrInvalid
	}
	for skipped := 0; skipped < offset; {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		items, err := reader.ReadDir(min(MaxListLimit, offset-skipped))
		if err != nil && err != io.EOF {
			return page, err
		}
		if len(items) == 0 {
			return page, fs.ErrInvalid
		}
		skipped += len(items)
	}
	var items []fs.DirEntry
	for len(items) < limit {
		if err = ctx.Err(); err != nil {
			return page, err
		}
		var batch []fs.DirEntry
		batch, err = reader.ReadDir(limit - len(items))
		if err != nil && err != io.EOF {
			return page, err
		}
		items = append(items, batch...)
		if err == io.EOF {
			break
		}
		if len(batch) == 0 {
			return page, io.ErrNoProgress
		}
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		name := item.Name()
		if name == "." || strings.Contains(name, "/") || !ValidPath(name) {
			return Page{}, fs.ErrInvalid
		}
		entry := Entry{Name: name}
		switch {
		case item.IsDir():
			entry.Kind = "directory"
		case item.Type().IsRegular():
			entry.Kind = "file"
		default:
			continue
		}
		if kind != "" && kind != "all" && kind != entry.Kind {
			continue
		}
		if entry.Kind == "file" {
			info, err := item.Info()
			if err != nil {
				return Page{}, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			size := info.Size()
			if size >= 0 {
				entry.SizeBytes = &size
			}
		}
		page.Entries = append(page.Entries, entry)
	}
	if len(items) == limit && err != io.EOF {
		next := offset + len(items)
		if next > MaxListOffset {
			return Page{}, errors.New("resource directory exceeds the pagination limit")
		}
		page.NextOffset = &next
	}
	return page, nil
}
