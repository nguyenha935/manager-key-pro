package hostpath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// native đổi một đường dẫn kiểu Unix của bảng ca thành đường dẫn tuyệt đối của
// hệ đang chạy test: "/etc/a.yaml" không phải đường dẫn tuyệt đối trên Windows.
func native(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}
	if flag, path, ok := strings.Cut(s, "=/"); ok {
		return flag + "=" + native("/"+path)
	}
	if strings.HasPrefix(s, "/") {
		return "C:" + filepath.FromSlash(s)
	}
	return s
}

func TestAutoCandidatesFollowsCPAOrder(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		env    map[string]string
		wd     string
		path   string
		source string
	}{
		{"workdir", []string{"/opt/cpa/cli-proxy-api"}, nil, "/opt/cpa", "/opt/cpa/config.yaml", SourceWorkdir},
		{"flag space", []string{"cpa", "-config", "/etc/cpa.yaml"}, nil, "/opt/cpa", "/etc/cpa.yaml", SourceFlag},
		{"flag double dash", []string{"cpa", "--config", "/etc/cpa.yaml"}, nil, "/w", "/etc/cpa.yaml", SourceFlag},
		{"flag equals", []string{"cpa", "-config=/etc/a.yaml"}, nil, "/w", "/etc/a.yaml", SourceFlag},
		{"flag double equals", []string{"cpa", "--config=/etc/b.yaml"}, nil, "/w", "/etc/b.yaml", SourceFlag},
		{"flag relative", []string{"cpa", "-config", "conf/c.yaml"}, nil, "/srv", "/srv/conf/c.yaml", SourceFlag},
		{"docker", []string{"./CLIProxyAPI"}, nil, "/CLIProxyAPI", "/CLIProxyAPI/config.yaml", SourceWorkdir},
		{"pgstore beats flag", []string{"cpa", "-config", "/etc/x.yaml"}, map[string]string{"PGSTORE_DSN": "postgres://x"}, "/w", "/w/pgstore/config/config.yaml", SourceStore},
		{"pgstore local path", nil, map[string]string{"PGSTORE_DSN": "x", "PGSTORE_LOCAL_PATH": "/data"}, "/w", "/data/pgstore/config/config.yaml", SourceStore},
		{"objectstore writable", nil, map[string]string{"OBJECTSTORE_ENDPOINT": "s3", "WRITABLE_PATH": "/rw"}, "/w", "/rw/objectstore/config/config.yaml", SourceStore},
		{"gitstore lowercase env", nil, map[string]string{"gitstore_git_url": "https://g"}, "/w", "/w/gitstore/config/config.yaml", SourceStore},
		{"pg before git", nil, map[string]string{"PGSTORE_DSN": "x", "GITSTORE_GIT_URL": "y"}, "/w", "/w/pgstore/config/config.yaml", SourceStore},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := make([]string, len(tc.args))
			for i, a := range tc.args {
				args[i] = native(a)
			}
			env := make(map[string]string, len(tc.env))
			for k, v := range tc.env {
				env[k] = native(v)
			}
			want := native(tc.path)
			got := AutoCandidates(args, envOf(env), native(tc.wd))
			if len(got) != 1 || got[0].Path != want || got[0].Source != tc.source {
				t.Fatalf("AutoCandidates() = %+v, want %s (%s)", got, want, tc.source)
			}
		})
	}
	if got := AutoCandidates([]string{"cpa"}, envOf(nil), ""); len(got) != 0 {
		t.Fatalf("no workdir: got %+v, want none", got)
	}
}

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckAcceptsBothCPAShapes(t *testing.T) {
	dir := t.TempDir()
	oldShape := writeFile(t, dir, "old.yaml", "port: 8317\n")
	newShape := writeFile(t, dir, "new.yaml", "server:\n  port: 9000\n")
	noPort := writeFile(t, dir, "noport.yaml", "debug: true\n")
	if port, err := Check(oldShape); err != nil || port != 8317 {
		t.Fatalf("old shape: port=%d err=%v", port, err)
	}
	if port, err := Check(newShape); err != nil || port != 9000 {
		t.Fatalf("new shape: port=%d err=%v", port, err)
	}
	for name, p := range map[string]string{
		"no port": noPort, "missing": filepath.Join(dir, "none.yaml"),
		"directory": dir, "relative": "config.yaml", "empty": "",
	} {
		if _, err := Check(p); err == nil {
			t.Fatalf("%s: Check(%q) accepted", name, p)
		}
	}
}

func TestResolvePrecedenceAndReasons(t *testing.T) {
	dir := t.TempDir()
	good := writeFile(t, dir, "good.yaml", "port: 8317\n")
	other := writeFile(t, dir, "other.yaml", "port: 9001\n")
	auto := []Candidate{{Path: other, Source: SourceWorkdir}}

	r := Resolve(good, other, auto)
	if r.Path != good || r.Source != SourceManual || r.Port != 8317 {
		t.Fatalf("manual should win: %+v", r)
	}
	r = Resolve("", good, auto)
	if r.Path != good || r.Source != SourcePlugin {
		t.Fatalf("plugin config should beat auto: %+v", r)
	}
	r = Resolve(filepath.Join(dir, "typo.yaml"), "", auto)
	if r.Path != other || r.Source != SourceWorkdir || len(r.Tried) != 2 || r.Tried[0].Reason == "" {
		t.Fatalf("a broken manual path must fall through with a reason: %+v", r)
	}
	r = Resolve("", "", []Candidate{{Path: filepath.Join(dir, "none.yaml"), Source: SourceWorkdir}})
	if r.Path != "" || len(r.Tried) != 1 || r.Tried[0].Reason == "" {
		t.Fatalf("nothing usable must report not found: %+v", r)
	}
}
