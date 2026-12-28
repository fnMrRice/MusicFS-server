package playback

import (
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
)

// 保留源曲目的完整时长，仅在对外的时间轴上使用片段长度。
// 用千分之一帧比较，最后一次换算才向上取整，保证所有可定位的整数毫秒都小于终点。
func sequenceDuration(segment cuesheet.Segment, next []cuesheet.Segment, duration *int64) (int64, error) {
	if duration == nil || *duration <= 0 {
		return 0, domain.Fail("UNSUPPORTED", "CUE playback requires a known audio duration")
	}
	const fps = cuesheet.FramesPerSecond
	start := segment.StartFrames * 1000
	end := min(*duration, timeline.MaxPositionMs) * fps
	invalid := domain.Fail("INVALID_ARGUMENT", "CUE segment is outside the audio duration")
	if !segment.Valid() || start >= end {
		return 0, invalid
	}
	if segment.EndFrames != nil {
		// 文件探测结果仅有毫秒精度，允许终点的小数毫秒被截断。
		end = *segment.EndFrames * 1000
		if end/fps > *duration {
			return 0, invalid
		}
	} else if *duration > timeline.MaxPositionMs {
		return 0, invalid
	}
	total := (end - start + fps - 1) / fps
	if len(next) > 0 {
		// 末曲可能延伸至文件尾，必须至少存在一个可定位的整数毫秒。前面各曲至少一帧。
		last := next[len(next)-1].StartFrames
		if ((last-segment.StartFrames)*1000+fps-1)/fps >= total {
			return 0, invalid
		}
	}
	return total, nil
}

func cloneSegments(segments []cuesheet.Segment) []cuesheet.Segment {
	if segments == nil {
		return nil
	}
	out := make([]cuesheet.Segment, len(segments))
	for i := range segments {
		out[i] = *segments[i].Clone()
	}
	return out
}

func (d Description) snapshot() Description {
	d.Cue = d.Cue.Clone()
	d.CueNext = cloneSegments(d.CueNext)
	if d.SeekableRange != nil {
		r := *d.SeekableRange
		d.SeekableRange = &r
	}
	return d
}
