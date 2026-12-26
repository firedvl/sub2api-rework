package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A second of audio or a long list of tools is one message of more than 32 KB.
func TestGrokVoiceClientsCanSendLargeMessages(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		conn.SetReadLimit(-1)
		for {
			kind, message, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			got := `{"type":"input_audio_buffer.committed","audio":"` + gjson.GetBytes(message, "audio").String() + `"}`
			_ = conn.Write(r.Context(), kind, []byte(got))
		}
	}))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	svc := &OpenAIGatewayService{}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream, _, _, err := newDefaultOpenAIWSClientDialer().Dial(ctx, "ws"+strings.TrimPrefix(provider.URL, "http"), nil, "")
		if err != nil {
			return
		}
		defer func() { _ = upstream.Close() }()
		client, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		_, err = svc.ProxyGrokRealtimeConn(ctx, nil, client, &GrokRealtimeUpstream{conn: upstream})
		_ = client.Close(coderws.StatusInternalError, err.Error())
	}))
	defer gateway.Close()

	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(gateway.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = client.CloseNow() }()
	client.SetReadLimit(-1)
	for _, size := range []int{1 << 10, 64 << 10, 4 << 20} {
		audio := strings.Repeat("A", size)
		require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"input_audio_buffer.append","audio":"`+audio+`"}`)))

		_, answer, err := client.Read(ctx)
		require.NoError(t, err, "%d bytes", size)
		require.Len(t, gjson.GetBytes(answer, "audio").String(), size)
	}
}
