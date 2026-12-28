package cuesheet

import "errors"

// 一次播放最多覆盖一张碟的 999 首曲目。单张 CUE 文件的解析上限仍为 MaxTracks。
const MaxContinuations = 998

// Merge 只合并同一来源上已按播放顺序排列、逐帧相接的区间。
// 未传首曲及后续曲目表示播放原文件。返回值独立于请求，供处理计划和缓存共用。
func Merge(first *Segment, next []Segment) (*Segment, error) {
	if first == nil && next == nil {
		return nil, nil
	}
	if first == nil || !first.Valid() || (next != nil && len(next) == 0) || len(next) > MaxContinuations {
		return nil, errors.New("invalid CUE sequence")
	}
	span := *first
	for _, part := range next {
		if span.EndFrames == nil || *span.EndFrames != part.StartFrames || !part.Valid() {
			return nil, errors.New("CUE segments must be contiguous and ordered")
		}
		span.EndFrames = part.EndFrames
	}
	return span.Clone(), nil
}
