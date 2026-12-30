package health

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jusoaresg/gorgon/pkg/schemas"
	"github.com/stretchr/testify/assert"
)

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestCheckTelegram_ErrorsNeverShowTheToken(t *testing.T) {
	tests := []struct {
		name, token string
		err         error
		want        string
	}{
		{"network failure", "123:SECRET", errors.New("no such host"), "Could not reach Telegram: no such host"},
		{"timeout", "123:SECRET", context.DeadlineExceeded, "Telegram took too long to answer"},
		{"malformed token", "123:SECRET%zz", nil, "Bot token is not valid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{httpClient: &http.Client{Transport: failingTransport{tt.err}}}
			check := s.checkTelegram(context.Background(), schemas.ConfigFile{TelegramBotApiKey: tt.token})

			assert.Equal(t, StatusUnhealthy, check.Status)
			assert.Equal(t, tt.want, check.Message)
			assert.NotContains(t, check.Message, "SECRET")
		})
	}
}
