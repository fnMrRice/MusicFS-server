package api

import (
	"net/http"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/src/plugins/settings"
)

// RegisterPluginSettings 只允许调用已注册插件的声明式字段和动作。
func (s *Server) RegisterPluginSettings(service *settings.Service) {
	s.Handle("GET /api/v1/plugin-settings/{pluginId}", true, false, func(w http.ResponseWriter, r *http.Request) error {
		page, err := service.Read(r.Context(), domain.LibraryScope, r.PathValue("pluginId"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, page)
	})
	// 目录设置可以包含两组各 64 条路径，提交时沿用单个插件配置文件的容量上限。
	const maxSettingsBytes = 1 << 20
	s.registerBounded("PUT /api/v1/plugin-settings/{pluginId}", true, true, s.options.ControlTimeout, maxSettingsBytes, func(w http.ResponseWriter, r *http.Request) error {
		var input settings.Request
		if err := decodeJSONLimit(w, r, &input, maxSettingsBytes); err != nil {
			return err
		}
		page, err := service.Update(r.Context(), domain.LibraryScope, r.PathValue("pluginId"), input)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusOK, page)
	})
	s.Handle("POST /api/v1/plugin-settings/{pluginId}/actions/{actionId}", true, true, func(w http.ResponseWriter, r *http.Request) error {
		var input struct{}
		if err := DecodeJSON(w, r, &input); err != nil {
			return err
		}
		job, err := service.Execute(r.Context(), domain.LibraryScope, r.PathValue("pluginId"), r.PathValue("actionId"), r.Header.Get("Idempotency-Key"))
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusAccepted, job)
	})
}
