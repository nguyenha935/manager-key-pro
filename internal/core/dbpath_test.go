package core

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveDBPathExplicitCreatesParentAndNeverFallsBack(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(root, "a", "b", "mkp.db")
	loc, err := resolveDBPath(want, "", root, root)
	if err != nil || loc.Path != want || loc.Source != dbSourcePlugin {
		t.Fatalf("explicit: %+v %v", loc, err)
	}
	if info, errStat := os.Stat(filepath.Dir(want)); errStat != nil || !info.IsDir() {
		t.Fatalf("parent directory was not created: %v", errStat)
	}
	blocker := filepath.Join(root, "file")
	if errWrite := os.WriteFile(blocker, nil, 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}
	if loc, err := resolveDBPath(filepath.Join(blocker, "x", "mkp.db"), "", root, root); err == nil {
		t.Fatalf("an unusable explicit db_path must fail, got %+v", loc)
	}
}

func TestResolveDBPathDefaultsNextToCPAConfig(t *testing.T) {
	cpaDir := t.TempDir()
	loc, err := resolveDBPath("", filepath.Join(cpaDir, "config.yaml"), "/elsewhere", t.TempDir())
	if err != nil || loc.Path != filepath.Join(cpaDir, dbFileName) || loc.Source != dbSourceCPADir {
		t.Fatalf("next to config: %+v %v", loc, err)
	}
	wd := t.TempDir()
	loc, err = resolveDBPath("", "", wd, t.TempDir())
	if err != nil || loc.Path != filepath.Join(wd, dbFileName) || loc.Source != dbSourceWorkdir {
		t.Fatalf("workdir: %+v %v", loc, err)
	}
}

func TestResolveDBPathFallbackOnlyWhenNoFileAndNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ghi được vào thư mục chỉ đọc, không dựng được ca này")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows không chặn ghi vào thư mục bằng chmod, không dựng được ca này")
	}
	ro := t.TempDir()
	user := t.TempDir()
	if errChmod := os.Chmod(ro, 0o500); errChmod != nil {
		t.Fatal(errChmod)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	loc, err := resolveDBPath("", filepath.Join(ro, "config.yaml"), "", user)
	if err != nil || loc.Source != dbSourceFallback || loc.Warning == "" ||
		loc.Path != filepath.Join(user, "manager-key-pro", dbFileName) {
		t.Fatalf("fallback: %+v %v", loc, err)
	}
}

func TestResolveDBPathKeepsExistingFileInReadOnlyDir(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, dbFileName)
	if errWrite := os.WriteFile(existing, []byte("x"), 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}
	if errChmod := os.Chmod(dir, 0o500); errChmod != nil {
		t.Fatal(errChmod)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	loc, err := resolveDBPath("", filepath.Join(dir, "config.yaml"), "", t.TempDir())
	if err != nil || loc.Path != existing || loc.Source != dbSourceCPADir {
		t.Fatalf("an existing data file must never be swapped for an empty one: %+v %v", loc, err)
	}
}

func TestVolumeWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("điểm gắn đọc từ /proc, chỉ có trong container Linux")
	}
	mounts := []string{"/", "/CLIProxyAPI/config.yaml", "/CLIProxyAPI/plugins", "/root/.cli-proxy-api", "/CLIProxyAPI/logs"}
	if w := volumeWarning("/CLIProxyAPI/mkp.db", true, mounts); w == "" {
		t.Fatal("db on the container root must warn")
	}
	if w := volumeWarning("/CLIProxyAPI/plugins/mkp.db", true, mounts); w != "" {
		t.Fatalf("db on a volume must not warn: %s", w)
	}
	if w := volumeWarning("/CLIProxyAPI/mkp.db", false, mounts); w != "" {
		t.Fatalf("outside a container must not warn: %s", w)
	}
	if got := mountPointOf("/CLIProxyAPI/pluginsX", mounts); got != "/" {
		t.Fatalf("prefix must stop at a path boundary, got %s", got)
	}
}

func TestParseMountInfoUnescapes(t *testing.T) {
	in := "36 35 98:0 /mnt1 /mnt\\040space rw,noatime master:1 - ext3 /dev/root rw\n" +
		"22 1 0:20 / / rw - overlay overlay rw\n"
	got := parseMountInfo(bufio.NewScanner(strings.NewReader(in)))
	if len(got) != 2 || got[0] != "/mnt space" || got[1] != "/" {
		t.Fatalf("parseMountInfo() = %q", got)
	}
}
