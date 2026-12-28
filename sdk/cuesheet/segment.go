package cuesheet

import (
	"bytes"
	"encoding/json"
	"errors"
)

// MaxSegmentFrames 对齐播放时间轴支持的 24 小时上限。
const MaxSegmentFrames = 24 * 60 * 60 * FramesPerSecond

// Segment 使用源文件的 CUE 帧，包含起点，不含终点。末曲可省略终点，播放到文件尾。
type Segment struct {
	StartFrames int64  `json:"startFrames"`
	EndFrames   *int64 `json:"endFrames,omitempty"`
}

func (s Segment) Valid() bool {
	return s.StartFrames >= 0 && s.StartFrames < MaxSegmentFrames &&
		(s.EndFrames == nil || (*s.EndFrames > s.StartFrames && *s.EndFrames <= MaxSegmentFrames))
}

// Clone 隔离播放请求、会话和处理器各自持有的时间范围。
func (s *Segment) Clone() *Segment {
	if s == nil {
		return nil
	}
	c := *s
	if s.EndFrames != nil {
		end := *s.EndFrames
		c.EndFrames = &end
	}
	return &c
}

// Equal 按帧位置比较两个分段，区分整轨与从零帧开始的分段。
func (s *Segment) Equal(other *Segment) bool {
	if s == nil || other == nil {
		return s == other
	}
	if s.StartFrames != other.StartFrames {
		return false
	}
	if s.EndFrames == nil || other.EndFrames == nil {
		return s.EndFrames == other.EndFrames
	}
	return *s.EndFrames == *other.EndFrames
}

// UnmarshalJSON 区分起点零、缺失起点与空值，防止错误的区间被当作整轨。
func (s *Segment) UnmarshalJSON(raw []byte) error {
	var fields struct {
		Start *int64          `json:"startFrames"`
		End   json.RawMessage `json:"endFrames"`
	}
	invalid := errors.New("invalid CUE segment")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&fields) != nil || fields.Start == nil {
		return invalid
	}
	seg := Segment{StartFrames: *fields.Start}
	if fields.End != nil && (json.Unmarshal(fields.End, &seg.EndFrames) != nil || seg.EndFrames == nil) {
		return invalid
	}
	if !seg.Valid() {
		return invalid
	}
	*s = seg
	return nil
}
