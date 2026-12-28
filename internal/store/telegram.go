package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Telegram là cấu hình nối workbench với một bot Telegram: workbench gửi thông báo qua bot và nhận lệnh từ đúng một
// người đã ghép đôi.
type Telegram struct {
	Token   string `json:"token"`   // token của bot do BotFather cấp; không bao giờ trả về giao diện
	Enabled bool   `json:"enabled"` // tắt thì workbench không nối tới Telegram
	Details bool   `json:"details"` // gửi kèm nội dung: plan, câu hỏi, trả lời của agent, diff
	Starts  bool   `json:"starts"`  // báo cả khi agent tự bắt đầu chạy: theo lịch, tới giờ hẹn, tới lượt sau task khác
	// DigestAt là giờ gửi tóm tắt trong ngày, dạng HH:MM theo giờ máy; rỗng là không gửi. DigestDay là ngày gần nhất
	// đã gửi (YYYY-MM-DD), để mỗi ngày chỉ gửi một lần kể cả khi workbench mở lại.
	DigestAt  string `json:"digestAt"`
	DigestDay string `json:"digestDay"`
	BotName   string `json:"botName"` // username của bot, do Telegram trả về

	// Người duy nhất được nhận thông báo và ra lệnh. UserID bằng 0 là chưa ghép đôi.
	UserID   int64  `json:"userId"`
	ChatID   int64  `json:"chatId"`
	UserName string `json:"userName"`

	Last TelegramChoice `json:"last"` // lựa chọn của lần tạo task gần nhất qua Telegram, để chọn lại bằng một nút
}

// TelegramChoice là người nhận và project của một task tạo qua Telegram.
type TelegramChoice struct {
	Assignee   string `json:"assignee"`
	ProviderID int64  `json:"providerId"`
	CrewID     int64  `json:"crewId"`
	ProjectID  int64  `json:"projectId"`
	Model      string `json:"model"`
}

// GetTelegram đọc cấu hình Telegram; chưa cấu hình thì trả về mặc định (tắt, có gửi kèm nội dung).
func (s *Store) GetTelegram(ctx context.Context) (Telegram, error) {
	def := Telegram{Details: true}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'telegram'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	cfg := def
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return def, nil
	}
	return cfg, nil
}

func (s *Store) SaveTelegram(ctx context.Context, cfg Telegram) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES ('telegram', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(raw))
	return err
}
