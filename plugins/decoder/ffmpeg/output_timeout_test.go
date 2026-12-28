package audioffmpeg

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

func TestAudioOutputRenewsOnDeliveryUnderBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		ctx, output, stop := watchAudioOutput(t.Context(), writer)
		defer stop()
		done := make(chan error, 1)
		go func() {
			for i := range 4 {
				if _, err := output.Write([]byte{byte(i)}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()

		// 模拟浏览器间歇取数，四次写入横跨 116 分钟。每次读取前写入都处于阻塞状态。
		for i := range 4 {
			synctest.Wait()
			time.Sleep(29 * time.Minute)
			if ctx.Err() != nil {
				t.Fatalf("worker stopped before chunk %d: %v", i, context.Cause(ctx))
			}
			var b [1]byte
			if _, err := io.ReadFull(reader, b[:]); err != nil || b[0] != byte(i) {
				t.Fatalf("chunk %d: got %v, %v", i, b, err)
			}
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		// 最后一次写入完成后仍应有完整的 30 分钟，随后无进展则停止。
		time.Sleep(30*time.Minute - time.Second)
		if ctx.Err() != nil {
			t.Fatal("idle timeout started before the final write completed")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if context.Cause(ctx) != context.DeadlineExceeded {
			t.Fatalf("missing output stall timeout: %v", context.Cause(ctx))
		}
	})
}

func TestAudioOutputEmptyWriteCannotRenewTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, output, stop := watchAudioOutput(t.Context(), io.Discard)
		defer stop()
		time.Sleep(29 * time.Minute)
		if _, err := output.Write(nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if context.Cause(ctx) != context.DeadlineExceeded {
			t.Fatalf("empty write extended a stalled output: %v", context.Cause(ctx))
		}
	})
}

func TestAudioOutputRespectsCallerDeadlineAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		ctx, output, stop := watchAudioOutput(parent, io.Discard)
		defer stop()
		time.Sleep(time.Minute)
		if _, err := output.Write([]byte{1}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("progress extended the caller deadline: %v", ctx.Err())
		}

		playing, pause := context.WithCancel(t.Context())
		ctx, output, cleanup := watchAudioOutput(playing, io.Discard)
		defer cleanup()
		pause()
		if n, err := output.Write([]byte{1}); n != 0 || err != context.Canceled || ctx.Err() != context.Canceled {
			t.Fatalf("write after playback cancellation: n=%d err=%v", n, err)
		}
	})
}
