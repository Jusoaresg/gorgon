package dtos

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShowDto_NetworkName(t *testing.T) {
	tests := []struct {
		name     string
		jsonBody string
		want     string
	}{
		{
			name: "broadcast network only",
			jsonBody: `{
				"id": 82,
				"name": "Game of Thrones",
				"network": {"id": 8, "name": "HBO"},
				"webChannel": null
			}`,
			want: "HBO",
		},
		{
			name: "streaming webChannel only",
			jsonBody: `{
				"id": 2993,
				"name": "Stranger Things",
				"network": null,
				"webChannel": {"id": 1, "name": "Netflix"}
			}`,
			want: "Netflix",
		},
		{
			name: "neither network nor webChannel",
			jsonBody: `{
				"id": 99999,
				"name": "Indie OVA",
				"network": null,
				"webChannel": null
			}`,
			want: "",
		},
		{
			name: "missing both fields",
			jsonBody: `{
				"id": 99998,
				"name": "Unknown Origin"
			}`,
			want: "",
		},
		{
			name: "network takes precedence over webChannel",
			jsonBody: `{
				"id": 169,
				"name": "Breaking Bad",
				"network": {"id": 20, "name": "AMC"},
				"webChannel": {"id": 1, "name": "Netflix"}
			}`,
			want: "AMC",
		},
		{
			name: "blank network name falls back to webChannel",
			jsonBody: `{
				"id": 500,
				"name": "Simulcast Anime",
				"network": {"name": "   "},
				"webChannel": {"name": " Crunchyroll "}
			}`,
			want: "Crunchyroll",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var dto ShowDto
			require.NoError(t, json.Unmarshal([]byte(tc.jsonBody), &dto))
			assert.Equal(t, tc.want, dto.NetworkName())
		})
	}

	var nilDto *ShowDto
	assert.Equal(t, "", nilDto.NetworkName())
}
