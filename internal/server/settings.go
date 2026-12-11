package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"gitee.com/bujianjiurongyan/rypic/internal/scheduler"
)

// allowedSettings 是可通过接口修改的设置项白名单。
var allowedSettings = map[string]func(string) bool{
	scheduler.SettingDailyScan: func(v string) bool { return v == "on" || v == "off" },
	scheduler.SettingDailyScanHour: func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= 0 && n <= 23
	},
}

// handleGetSettings 返回可配置项。
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	out := make(map[string]string, len(allowedSettings))
	for key := range allowedSettings {
		v, err := s.opts.DB.Setting(r.Context(), key)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out[key] = v
	}
	writeJSON(w, out)
}

// handlePutSetting 修改单个设置项。
func (s *Server) handlePutSetting(w http.ResponseWriter, r *http.Request) {
	if s.opts.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "数据库未就绪")
		return
	}
	var payload struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	validate, ok := allowedSettings[payload.Key]
	if !ok {
		writeError(w, http.StatusBadRequest, "不支持的设置项")
		return
	}
	if !validate(payload.Value) {
		writeError(w, http.StatusBadRequest, "设置值无效")
		return
	}
	if err := s.opts.DB.SetSetting(r.Context(), payload.Key, payload.Value); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
