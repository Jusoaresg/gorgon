package service

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jusoaresg/gorgon/config"
	"github.com/jusoaresg/gorgon/external/telegram/schema"
	apiService "github.com/jusoaresg/gorgon/pkg/services"
)

var ErrTelegramNotConfigured = errors.New("telegram bot api key or chat id not configured")

var botTokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

// IsValidBotToken reports whether token has the format BotFather hands out (123456:ABC-DEF).
// The token becomes part of the request URL, so anything else must be rejected first.
func IsValidBotToken(token string) bool {
	return botTokenPattern.MatchString(token)
}

type TelegramService struct {
	ApiService *apiService.APIService
	Logger     *slog.Logger
	ApiKey     string
	ChatID     string
}

func NewTelegramService(logger *slog.Logger) (*TelegramService, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}

	if cfg.TelegramBotApiKey == "" || cfg.TelegramChatID == "" {
		return nil, ErrTelegramNotConfigured
	}

	return &TelegramService{
		ApiService: apiService.NewAPIService("https://api.telegram.org/", logger),
		Logger:     logger.WithGroup("telegramService"),
		ApiKey:     cfg.TelegramBotApiKey,
		ChatID:     cfg.TelegramChatID,
	}, nil
}

// NewTelegramClient creates a TelegramService instance for direct messaging (e.g. testing raw tokens)
func NewTelegramClient(logger *slog.Logger) *TelegramService {
	return &TelegramService{
		ApiService: apiService.NewAPIService("https://api.telegram.org/", logger),
		Logger:     logger.WithGroup("telegramService"),
	}
}

func BuildPersistentReplyKeyboard() *schema.ReplyKeyboardMarkup {
	return &schema.ReplyKeyboardMarkup{
		ResizeKeyboard:        true,
		IsPersistent:          true,
		InputFieldPlaceholder: "Type / for commands or tap a button...",
		Keyboard: [][]schema.KeyboardButton{
			{
				{Text: "📅 Today"},
				{Text: "📥 Downloads"},
			},
			{
				{Text: "📺 Shows"},
				{Text: "⏳ Wanted"},
			},
		},
	}
}

func DefaultBotCommands() []schema.BotCommand {
	return []schema.BotCommand{
		{Command: "summary", Description: "Today's scheduled releases"},
		{Command: "downloads", Description: "Active transfers & torrent controls"},
		{Command: "shows", Description: "Library series & control center"},
		{Command: "wanted", Description: "Released missing/wanted episodes"},
		{Command: "history", Description: "Recent activity (e.g. /history failed, /history 10)"},
		{Command: "add", Description: "Search TVMaze & add a new series"},
		{Command: "ping", Description: "Check bot connection & refresh keyboard"},
	}
}

func (s *TelegramService) RegisterBotCommands(token string) error {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	resp, err := s.ApiService.Post(fmt.Sprintf("bot%s/setMyCommands", token), schema.SetMyCommandsRequest{
		Commands: DefaultBotCommands(),
	}, nil, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram setMyCommands error: status %d", resp.StatusCode)
	}
	return nil
}

func (s *TelegramService) sendRawMessage(token, chatID, message string, replyMarkup any) error {
	resp, err := s.ApiService.Post(fmt.Sprintf("bot%s/sendMessage", token), schema.SendMessage{
		ChatID:    chatID,
		Text:      message,
		ParseMode: "HTML",
		LinkPreviewOptions: &schema.LinkPreviewOptions{
			IsDisabled: true,
		},
		ReplyMarkup: replyMarkup,
	}, nil, nil)

	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram api error: status %d", resp.StatusCode)
	}

	return nil
}

func (s *TelegramService) SendMessageWithMarkup(token, chatID, message string, replyMarkup *schema.InlineKeyboardMarkup) error {
	var markup any
	if replyMarkup != nil {
		markup = replyMarkup
	}
	return s.sendRawMessage(token, chatID, message, markup)
}

func (s *TelegramService) SendMessageWithReplyKeyboard(token, chatID, message string, replyKeyboard *schema.ReplyKeyboardMarkup) error {
	var markup any
	if replyKeyboard != nil {
		markup = replyKeyboard
	}
	return s.sendRawMessage(token, chatID, message, markup)
}

func (s *TelegramService) SendMessage(token, chatID, message string) error {
	return s.sendRawMessage(token, chatID, message, nil)
}

func (s *TelegramService) SendNotification(message string) error {
	if s.ApiKey == "" || s.ChatID == "" {
		return ErrTelegramNotConfigured
	}
	return s.SendMessage(s.ApiKey, s.ChatID, message)
}

func (s *TelegramService) AnswerCallbackQuery(token, callbackQueryID, text string) error {
	if token == "" || callbackQueryID == "" {
		return nil
	}
	_, err := s.ApiService.Post(fmt.Sprintf("bot%s/answerCallbackQuery", token), schema.AnswerCallbackQueryRequest{
		CallbackQueryID: callbackQueryID,
		Text:            text,
	}, nil, nil)
	return err
}

func (s *TelegramService) EditMessageReplyMarkup(token, chatID string, messageID int64, replyMarkup *schema.InlineKeyboardMarkup) error {
	if token == "" || chatID == "" || messageID == 0 {
		return nil
	}
	_, err := s.ApiService.Post(fmt.Sprintf("bot%s/editMessageReplyMarkup", token), schema.EditMessageReplyMarkupRequest{
		ChatID:      chatID,
		MessageID:   messageID,
		ReplyMarkup: replyMarkup,
	}, nil, nil)
	return err
}

func (s *TelegramService) EditMessageText(token, chatID string, messageID int64, message string, replyMarkup *schema.InlineKeyboardMarkup) error {
	if token == "" || chatID == "" || messageID == 0 {
		return nil
	}
	_, err := s.ApiService.Post(fmt.Sprintf("bot%s/editMessageText", token), schema.EditMessageTextRequest{
		ChatID:    chatID,
		MessageID: messageID,
		Text:      message,
		ParseMode: "HTML",
		LinkPreviewOptions: &schema.LinkPreviewOptions{
			IsDisabled: true,
		},
		ReplyMarkup: replyMarkup,
	}, nil, nil)
	return err
}

func BuildSnatchedDefaultMarkup(releaseURL string, episodeID int64) *schema.InlineKeyboardMarkup {
	var row []schema.InlineKeyboardButton
	if releaseURL != "" && (strings.HasPrefix(releaseURL, "http://") || strings.HasPrefix(releaseURL, "https://")) {
		row = append(row, schema.InlineKeyboardButton{
			Text: "🔗 View Release",
			URL:  releaseURL,
		})
	}
	if episodeID > 0 {
		row = append(row, schema.InlineKeyboardButton{
			Text:         "⚙️ Options",
			CallbackData: fmt.Sprintf("ep_opt:%d", episodeID),
		})
	}
	if len(row) == 0 {
		return nil
	}
	return &schema.InlineKeyboardMarkup{
		InlineKeyboard: [][]schema.InlineKeyboardButton{row},
	}
}

func (s *TelegramService) SendEpisodeSnatched(input schema.EpisodeSnatchedTemplateInput) error {
	if s.ApiKey == "" || s.ChatID == "" {
		return ErrTelegramNotConfigured
	}

	msg := schema.FormatEpisodeSnatched(input)
	markup := BuildSnatchedDefaultMarkup(input.ReleaseURL, input.EpisodeID)

	return s.SendMessageWithMarkup(s.ApiKey, s.ChatID, msg, markup)
}

func (s *TelegramService) SendEpisodeDownloaded(input schema.EpisodeDownloadedTemplateInput) error {
	msg := schema.FormatEpisodeDownloaded(input)
	return s.SendNotification(msg)
}

func (s *TelegramService) SendReleaseBlacklisted(input schema.ReleaseBlacklistedTemplateInput) error {
	if s.ApiKey == "" || s.ChatID == "" {
		return ErrTelegramNotConfigured
	}

	msg := schema.FormatReleaseBlacklisted(input)

	var markup *schema.InlineKeyboardMarkup
	if input.ReleaseURL != "" && (strings.HasPrefix(input.ReleaseURL, "http://") || strings.HasPrefix(input.ReleaseURL, "https://")) {
		markup = &schema.InlineKeyboardMarkup{
			InlineKeyboard: [][]schema.InlineKeyboardButton{
				{
					{
						Text: "🔗 View Release",
						URL:  input.ReleaseURL,
					},
				},
			},
		}
	}

	return s.SendMessageWithMarkup(s.ApiKey, s.ChatID, msg, markup)
}

func (s *TelegramService) SendDailySummary(input schema.DailySummaryTemplateInput) error {
	msg := schema.FormatDailySummary(input)
	return s.SendNotification(msg)
}

func (s *TelegramService) SendTestNotification() error {
	msg := schema.FormatTestNotification()
	return s.SendNotification(msg)
}

func (s *TelegramService) GetLatestChatID(token string) (string, error) {
	if cached := GetLastSeenChatID(token); cached != "" {
		return cached, nil
	}

	PauseBotListenerPolling(4 * time.Second)

	var response schema.GetUpdatesResponse
	endpoint := fmt.Sprintf("bot%s/getUpdates", token)
	if err := s.ApiService.Get(endpoint, &response); err != nil {
		if cached := GetLastSeenChatID(token); cached != "" {
			return cached, nil
		}
		if cfg, cfgErr := config.LoadConfig(); cfgErr == nil && strings.TrimSpace(cfg.TelegramBotApiKey) == strings.TrimSpace(token) && cfg.TelegramChatID != "" {
			return cfg.TelegramChatID, nil
		}
		return "", fmt.Errorf("failed to fetch updates from Telegram: %w", err)
	}

	if !response.Ok {
		if response.Description != "" {
			return "", fmt.Errorf("telegram API error: %s", response.Description)
		}
		return "", errors.New("telegram API returned not ok")
	}

	if len(response.Result) == 0 {
		return "", errors.New("no messages found. Please send a message (e.g. /start) to your bot on Telegram first, then try again")
	}

	for i := len(response.Result) - 1; i >= 0; i-- {
		u := response.Result[i]
		if u.Message != nil && u.Message.Chat.ID != 0 {
			return strconv.FormatInt(u.Message.Chat.ID, 10), nil
		}
		if u.EditedMessage != nil && u.EditedMessage.Chat.ID != 0 {
			return strconv.FormatInt(u.EditedMessage.Chat.ID, 10), nil
		}
		if u.ChannelPost != nil && u.ChannelPost.Chat.ID != 0 {
			return strconv.FormatInt(u.ChannelPost.Chat.ID, 10), nil
		}
		if u.EditedChannelPost != nil && u.EditedChannelPost.Chat.ID != 0 {
			return strconv.FormatInt(u.EditedChannelPost.Chat.ID, 10), nil
		}
		if u.MyChatMember != nil && u.MyChatMember.Chat.ID != 0 {
			return strconv.FormatInt(u.MyChatMember.Chat.ID, 10), nil
		}
		if u.CallbackQuery != nil && u.CallbackQuery.Message != nil && u.CallbackQuery.Message.Chat.ID != 0 {
			return strconv.FormatInt(u.CallbackQuery.Message.Chat.ID, 10), nil
		}
	}

	return "", errors.New("no valid chat ID found in recent Telegram updates")
}
