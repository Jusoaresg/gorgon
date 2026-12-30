package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jusoaresg/gorgon/external/telegram/schema"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func TestDetectTelegramChatID_MissingToken(t *testing.T) {
	empty := ""
	payload := schema.TestTelegramRequest{
		TelegramBotApiKey: &empty,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/telegram/detect-chat-id", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e := echo.New()
	c := e.NewContext(req, rec)

	err := DetectTelegramChatID(c)
	assert.NoError(t, err)
	// If no token in body or config, returns 400 or whatever status
}

func TestTestTelegramConnection_MissingData(t *testing.T) {
	empty := ""
	payload := schema.TestTelegramRequest{
		TelegramBotApiKey: &empty,
		TelegramChatID:    &empty,
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/telegram/test", bytes.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e := echo.New()
	c := e.NewContext(req, rec)

	err := TestTelegramConnection(c)
	assert.NoError(t, err)
}

func TestTelegramHandlers_RejectMalformedToken(t *testing.T) {
	chatID := "42"
	handlers := map[string]echo.HandlerFunc{
		"test":           TestTelegramConnection,
		"detect-chat-id": DetectTelegramChatID,
	}
	for name, handle := range handlers {
		for _, token := range []string{"not-a-token", "123:abc/../../evil", "123:abc?x=1", "@evil.com", "123:"} {
			t.Run(name+" "+token, func(t *testing.T) {
				body, err := json.Marshal(schema.TestTelegramRequest{
					TelegramBotApiKey: &token,
					TelegramChatID:    &chatID,
				})
				assert.NoError(t, err)

				req := httptest.NewRequest(http.MethodPost, "/api/v1/telegram/"+name, bytes.NewReader(body))
				req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
				rec := httptest.NewRecorder()

				assert.NoError(t, handle(echo.New().NewContext(req, rec)))
				assert.Equal(t, http.StatusBadRequest, rec.Code)
				assert.Contains(t, rec.Body.String(), "BotFather")
			})
		}
	}
}
