package api

import (
	"net/http"

	"workbench/internal/telegram"
)

// ---------- Telegram ----------

func (s *server) getTelegram(*http.Request) (any, error) { return s.tg.View(), nil }

// putTelegram lưu token, công tắc bật/tắt và lựa chọn gửi kèm nội dung. Token không bao giờ được trả về.
func (s *server) putTelegram(r *http.Request) (any, error) {
	var req telegram.Input
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.tg.Save(r.Context(), req)
}

func (s *server) deleteTelegram(r *http.Request) (any, error) { return s.tg.Remove(r.Context()) }

func (s *server) pairTelegram(*http.Request) (any, error) { return s.tg.BeginPairing() }

func (s *server) unpairTelegram(r *http.Request) (any, error) { return s.tg.Unpair(r.Context()) }

func (s *server) testTelegram(r *http.Request) (any, error) {
	if err := s.tg.Test(r.Context()); err != nil {
		return nil, err
	}
	return s.tg.View(), nil
}
