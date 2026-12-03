package router

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"pfm-backend/internal/config"
)

// TestClientIPBehindProxy: behind a trusted proxy the client IP is the
// address the proxy saw, not whatever the client put in X-Forwarded-For, so a
// new header value per request does not give a new rate-limit bucket.
func TestClientIPBehindProxy(t *testing.T) {
	ipOf := func(t *testing.T, proxies []string, xff string) string {
		t.Helper()
		app := fiber.New(fiberConfig(config.Config{TrustedProxies: proxies}, slog.New(slog.DiscardHandler)))
		app.Get("/ip", func(c fiber.Ctx) error { return c.SendString(c.IP()) })
		req := httptest.NewRequest(fiber.MethodGet, "/ip", nil)
		if xff != "" {
			req.Header.Set(fiber.HeaderXForwardedFor, xff)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	// app.Test connects from 0.0.0.0, which plays the load balancer here.
	trusted := []string{"0.0.0.0"}
	cases := []struct{ name, xff, want string }{
		{"proxy appends the real client", "203.0.113.7", "203.0.113.7"},
		{"spoofed entries left of the real client", "6.6.6.6, 1.2.3.4, 203.0.113.7", "203.0.113.7"},
		{"garbage instead of an address", "x' OR 1=1, 203.0.113.7", "203.0.113.7"},
		{"trusted hops are skipped", "203.0.113.7, 0.0.0.0", "203.0.113.7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ipOf(t, trusted, tc.xff); got != tc.want {
				t.Fatalf("IP = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("header ignored without trusted proxies", func(t *testing.T) {
		if got := ipOf(t, nil, "6.6.6.6"); got != "0.0.0.0" {
			t.Fatalf("IP = %q, want the peer address", got)
		}
	})
}
