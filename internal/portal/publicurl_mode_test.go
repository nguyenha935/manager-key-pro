package portal

import "testing"

// Chế độ quyết định địa chỉ, không phải thứ tự tin cậy.
//
// Lỗi thật: config.yaml còn portal_public_url, admin chọn native, panel vẫn
// hiện domain — link đó không phục vụ bằng đường native nên user bấm vào là sai
// đường. Test này khoá hành vi theo từng chế độ.
func TestPublicURLForMode(t *testing.T) {
	const (
		domain = "https://api.example.com"
		tunnel = "https://x-y-z.trycloudflare.com"
		listen = "127.0.0.1:8788"
		path   = "/user"
	)
	cases := []struct {
		name       string
		mode       string
		configured string
		tunnelURL  string
		wantURL    string
		wantSource string
	}{
		{
			name: "named uses the declared domain",
			mode: TunnelNamed, configured: domain, tunnelURL: tunnel,
			wantURL: domain + path, wantSource: "configured",
		},
		{
			name: "named without a domain falls back to the listener, not the tunnel",
			mode: TunnelNamed, configured: "", tunnelURL: tunnel,
			wantURL: "http://" + listen + path, wantSource: "listen",
		},
		{
			name: "quick uses the tunnel even when a domain is declared",
			mode: TunnelQuick, configured: domain, tunnelURL: tunnel,
			wantURL: tunnel + path, wantSource: "tunnel",
		},
		{
			name: "quick without a live tunnel shows the listener, never the domain",
			mode: TunnelQuick, configured: domain, tunnelURL: "",
			wantURL: "http://" + listen + path, wantSource: "listen",
		},
		{
			name: "native ignores both the domain and the tunnel",
			mode: TunnelOff, configured: domain, tunnelURL: tunnel,
			wantURL: "http://" + listen + path, wantSource: "listen",
		},
		{
			// Mode rỗng = chưa ai chọn (cài đặt cũ chỉ khai portal_public_url
			// trong config.yaml). Nó phải dùng domain đã khai — khác hẳn "off"
			// là admin chủ động chọn native.
			name: "empty mode with a declared domain behaves as named",
			mode: "", configured: domain, tunnelURL: tunnel,
			wantURL: domain + path, wantSource: "configured",
		},
		{
			name: "empty mode with nothing declared behaves as native",
			mode: "", configured: "", tunnelURL: "",
			wantURL: "http://" + listen + path, wantSource: "listen",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL := PublicURLForMode(tc.mode, tc.configured, tc.tunnelURL, listen, path)
			if gotURL != tc.wantURL {
				t.Errorf("PublicURLForMode(%q) = %q, want %q", tc.mode, gotURL, tc.wantURL)
			}
			gotSource := SourceForMode(tc.mode, tc.configured, tc.tunnelURL)
			if gotSource != tc.wantSource {
				t.Errorf("SourceForMode(%q) = %q, want %q", tc.mode, gotSource, tc.wantSource)
			}
		})
	}
}
