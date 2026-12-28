// Package commentavatars 按需读取插件已返回的头像，缓存仅在当前服务器进程内有效。
package commentavatars

import (
	"container/list"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/online"
	"github.com/fnMrRice/MusicFS-server/src/core/domain"
)

const (
	maxEntries = 768
	lifetime   = 24 * time.Hour
)

type entry struct {
	key, url               string
	validUntil, freshUntil time.Time
	png                    []byte
	err                    error
	pending                chan struct{}
}

type Cache struct {
	mu        sync.Mutex
	order     list.List
	entries   map[string]*list.Element
	slots     chan struct{}
	transport http.RoundTripper
	disabled  bool
}

func New() *Cache { return NewWithTransport(nil) }

// NewWithTransport 仅供宿主装配受信任的传输。默认使用 HTTP 文件插件的公网传输。
func NewWithTransport(transport http.RoundTripper) *Cache {
	return &Cache{entries: make(map[string]*list.Element), slots: make(chan struct{}, 4), transport: transport}
}

// DisableRemoteFiles 在装配阶段应用 HTTP 文件插件的启停状态。
func (c *Cache) DisableRemoteFiles() { c.disabled = true }

// Register 只登记平台返回的、已规范化的 HTTPS 图片地址。头像键不包含账号或会话信息。
func (c *Cache) Register(raw string, imageHosts []string) string {
	if c.disabled || raw == "" || len(raw) > 2048 {
		return ""
	}
	policy := online.ResourcePolicy{ImageHosts: imageHosts}
	url, err := policy.ImageURL(raw)
	if err != nil || url == nil || *url != raw || policy.Validate() != nil {
		return ""
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	c.mu.Lock()
	defer c.mu.Unlock()
	el := c.entries[key]
	if el == nil {
		if len(c.entries) >= maxEntries {
			old := c.order.Back()
			delete(c.entries, old.Value.(*entry).key)
			c.order.Remove(old)
		}
		el = c.order.PushFront(&entry{key: key, url: raw})
		c.entries[key] = el
	}
	c.order.MoveToFront(el)
	el.Value.(*entry).validUntil = time.Now().Add(lifetime)
	return "/api/v1/comment-avatars/" + key
}

// Serve 在鉴权后的媒体路由中交付同源缩略图，客户端不能指定远端地址。
func (c *Cache) Serve(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return domain.Fail("INVALID_ARGUMENT", "Unexpected avatar query")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	data, err := c.get(ctx, r.PathValue("key"))
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return nil
	}
	_, err = w.Write(data)
	return err
}

func (c *Cache) get(ctx context.Context, key string) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		el := c.entries[key]
		if c.disabled || el == nil || time.Now().After(el.Value.(*entry).validUntil) {
			c.mu.Unlock()
			return nil, domain.Fail("NOT_FOUND", "Avatar reference is unavailable")
		}
		c.order.MoveToFront(el)
		item := el.Value.(*entry)
		if time.Now().Before(item.freshUntil) {
			data, err := item.png, item.err
			c.mu.Unlock()
			return data, err
		}
		if pending := item.pending; pending != nil {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-pending:
				continue
			}
		}
		item.pending = make(chan struct{})
		c.mu.Unlock()

		data, err := c.download(ctx, item.url)
		c.mu.Lock()
		// 取消首个请求后，其余等待者可以接手。平台失败短暂缓存以限制重复请求。
		if ctx.Err() == nil {
			item.png, item.err = data, err
			item.freshUntil = time.Now().Add(6 * time.Hour)
			if err != nil {
				item.freshUntil = time.Now().Add(30 * time.Second)
			}
		}
		close(item.pending)
		item.pending = nil
		c.mu.Unlock()
		return data, err
	}
}
