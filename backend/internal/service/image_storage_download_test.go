//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func rewriteImageURL(uploader *ImageResultUploader, imageURL string) error {
	result, err := json.Marshal(map[string]any{"data": []map[string]string{{"url": imageURL}}})
	if err != nil {
		return err
	}
	_, err = uploader.Rewrite(context.Background(), "imgtask_download", result)
	return err
}

func TestImageDownloadNeverReachesThisMachine(t *testing.T) {
	var hits atomic.Int64
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer internal.Close()
	port := internal.URL[strings.LastIndex(internal.URL, ":"):]

	for name, imageURL := range map[string]string{
		"an address":                       internal.URL,
		"a name that DNS leads here":       "http://localhost" + port,
		"IPv4 written as IPv6":             "http://[::ffff:127.0.0.1]" + port,
		"the unspecified address":          "http://0.0.0.0" + port,
		"a redirect from a public address": "http://pictures.example.com/redirect",
	} {
		t.Run(name, func(t *testing.T) {
			hits.Store(0)
			client := defaultImageDownloadHTTPClient()
			transport := client.Transport
			if transport == nil {
				transport = http.DefaultTransport
			}
			client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "pictures.example.com" {
					return transport.RoundTrip(req)
				}
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": {internal.URL}},
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})
			storage := &fakeImageStorage{}

			err := rewriteImageURL(NewImageResultUploader(storage, "images/", 0, client), imageURL)

			require.Zero(t, hits.Load(), "the request must not arrive")
			require.Error(t, err)
			require.Empty(t, storage.saved)
		})
	}
}

func TestImageDownloadRefusesOnlyLocalAndMetadataAddresses(t *testing.T) {
	for address, refused := range map[string]bool{
		"127.0.0.1":              true,
		"127.8.8.8":              true,
		"0.0.0.0":                true,
		"::1":                    true,
		"::":                     true,
		"::ffff:127.0.0.1":       true,
		"169.254.169.254":        true,
		"::ffff:169.254.169.254": true,
		"169.254.170.2":          true,
		"169.254.0.23":           true,
		"fe80::1":                true,
		"fe80::1%eth0":           true,
		"100.100.100.200":        true,
		"fd00:ec2::254":          true,
		"fd20:ce::254":           true,
		// Providers in the operator's own network, a VPN, or behind a local TUN proxy.
		"10.0.0.5":      false,
		"172.18.0.4":    false,
		"192.168.1.20":  false,
		"100.101.102.3": false,
		"198.18.0.7":    false,
		"fd12:3456::1":  false,
		"93.184.216.34": false,
		"2606:4700::1":  false,
	} {
		require.Equal(t, refused, isRefusedImageAddress(netip.MustParseAddr(address)), address)
	}
}

func TestImageDownloadThroughAProxyChecksTheAddressInTheURL(t *testing.T) {
	var proxied atomic.Int64
	transport := &imageDownloadTransport{
		proxy: func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.example.com:3128") },
		direct: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("the proxy was not used")
		}),
		proxied: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			proxied.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(pngBytes)), Request: req}, nil
		}),
	}
	uploader := NewImageResultUploader(&fakeImageStorage{}, "images/", 0, &http.Client{Transport: transport})

	require.NoError(t, rewriteImageURL(uploader, "https://pictures.example.com/a.png"))
	require.EqualValues(t, 1, proxied.Load())
	require.Error(t, rewriteImageURL(uploader, "http://169.254.169.254/latest/meta-data/"))
	require.EqualValues(t, 1, proxied.Load())
}

func TestImageDownloadStoresPicturesOnly(t *testing.T) {
	for _, tt := range []struct {
		name, contentType, body, wantType string
	}{
		{name: "JSON from an internal service", contentType: "application/json", body: `{"token":"secret"}`},
		{name: "a page without a type", body: "<html><body>dashboard</body></html>"},
		{name: "text called binary", contentType: "application/octet-stream", body: "AccessKeyId: secret"},
		{name: "a picture called binary", contentType: "application/octet-stream", body: string(pngBytes), wantType: "image/png"},
		{name: "a format that Go does not know", contentType: "image/avif", body: "\x00\x00\x00\x20ftypavif", wantType: "image/avif"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				header := http.Header{}
				if tt.contentType != "" {
					header.Set("Content-Type", tt.contentType)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(tt.body)), Request: req}, nil
			})}
			storage := &fakeImageStorage{}

			err := rewriteImageURL(NewImageResultUploader(storage, "images/", 0, client), "https://pictures.example.com/a")

			if tt.wantType == "" {
				require.Error(t, err)
				require.Empty(t, storage.saved)
				return
			}
			require.NoError(t, err)
			require.Len(t, storage.saved, 1)
			require.Equal(t, tt.wantType, storage.saved[0].contentType)
		})
	}
}
