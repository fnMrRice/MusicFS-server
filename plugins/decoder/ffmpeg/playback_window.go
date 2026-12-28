package audioffmpeg

import (
	"fmt"
	"strconv"

	"github.com/fnMrRice/MusicFS-server/sdk/cuesheet"
)

func validPlaybackPosition(plan Plan) bool {
	if plan.PositionMs < 0 || plan.PositionMs > 24*60*60*1000 {
		return false
	}
	if plan.Cue == nil {
		return true
	}
	if !plan.Cue.Valid() {
		return false
	}
	end := int64(cuesheet.MaxSegmentFrames)
	if plan.Cue.EndFrames != nil {
		end = *plan.Cue.EndFrames
	}
	return plan.PositionMs*cuesheet.FramesPerSecond < (end-plan.Cue.StartFrames)*1000
}

func decoderInput(args []string, r StartRequest, stateless bool, rate int64) ([]string, pcmWindow) {
	target := r.Plan.PositionMs * rate / 1000
	window := pcmWindow{DiscardFrames: target}
	if stateless {
		window = pcmWindow{StartFrame: target}
	}
	cue := r.Plan.Cue
	if cue == nil {
		args = append(args, "-i", r.InputURL)
		if stateless {
			args = append(args, "-ss", strconv.FormatFloat(float64(r.Plan.PositionMs)/1000, 'f', 3, 64))
		}
		return args, window
	}

	// 有状态链从分段起点重建历史。无状态链跳过整秒，保留至少一秒供重采样预热。
	const fps = cuesheet.FramesPerSecond
	var skipSeconds int64
	if stateless {
		skipSeconds = max(0, r.Plan.PositionMs/1000-1)
	}
	first := cue.StartFrames + skipSeconds*fps
	// 为 MP3 等跨帧编码预留解码历史，避免整秒起点恰好落在不完整的解码块中。
	seekSeconds := max(0, first/fps-1)
	if seekSeconds > 0 {
		args = append(args, "-ss", strconv.FormatInt(seekSeconds, 10))
	}

	// 先按源采样率裁掉相邻曲目的内容，再重采样。48 kHz 下每个 CUE 帧恰好是
	// 640 个 PCM 帧，第二次裁切按样本精确执行段内定位和右开边界。
	trim := "atrim=start=" + cueTime(first-seekSeconds*fps)
	samples := fmt.Sprintf("atrim=start_sample=%d", window.StartFrame-skipSeconds*rate)
	if cue.EndFrames != nil {
		trim += ":end=" + cueTime(*cue.EndFrames-seekSeconds*fps)
		samples += fmt.Sprintf(":end_sample=%d", (*cue.EndFrames-first)*rate/fps)
	}
	filter := fmt.Sprintf("%s,asetpts=N/SR/TB,aresample=%d,%s,asetpts=N/SR/TB", trim, rate, samples)
	return append(args, "-i", r.InputURL, "-af", filter), window
}

// FFmpeg 的时间参数精度为微秒，直接从 CUE 帧换算，避免先取整到毫秒。
func cueTime(frames int64) string {
	const fps = cuesheet.FramesPerSecond
	return strconv.FormatInt((frames*1_000_000+fps/2)/fps, 10) + "us"
}
