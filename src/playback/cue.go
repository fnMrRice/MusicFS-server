package playback

import (
	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/playback/timeline"
)

// 保留源曲目的完整时长，仅在对外的时间轴上使用片段长度。
// 用千分之一帧比较，最后一次换算才向上取整，保证所有可定位的整数毫秒都小于终点。
func segmentDuration(segment cuesheet.Segment, duration *int64) (int64, error) {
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
	return (end - start + fps - 1) / fps, nil
}

func (d Description) snapshot() Description {
	d.Cue = d.Cue.Clone()
	if d.SeekableRange != nil {
		r := *d.SeekableRange
		d.SeekableRange = &r
	}
	return d
}
