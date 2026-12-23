// Package hostcfg đọc config.yaml của máy chủ CPA theo MỘT khuôn duy nhất.
//
// CPA 8 đổi khuôn tệp: "port" thành "server.port", danh sách khoá client
// "api-keys" thành "access.api-keys", và mỗi khối "<họ>-api-key" thành nhóm
// "api-keys.<họ>" có danh sách "keys". Máy chủ đọc được cả hai khuôn, kể cả tệp
// chuyển dở, và chỉ viết lại tệp sang khuôn mới khi có một lần lưu qua
// /v8/management. Mọi chỗ trong plugin đọc tệp này phải đi qua Read: một chỗ tự
// giải thẳng sẽ đọc ra rỗng đúng từ lần lưu đó, và danh mục sẽ coi mọi
// credential khai trong cấu hình là đã gỡ.
package hostcfg

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Read đọc tệp cấu hình của máy chủ và giải vào out theo khuôn CŨ, bất kể tệp
// đang ở khuôn nào. Kiểu của out dùng đúng tên khoá của khuôn cũ.
func Read(path string, out any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	root, err := legacy(raw)
	if err != nil {
		return err
	}
	return root.Decode(out)
}

// LocalAddr là địa chỉ để gọi máy chủ CPA từ chính máy của nó: loopback khi nó nghe mọi
// interface, và đúng địa chỉ đã khai khi nó chỉ nghe ở đó.
func LocalAddr(host string, port int) string {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// ServerAddr đọc LocalAddr từ tệp cấu hình, rỗng khi không đọc được hay tệp không khai cổng.
func ServerAddr(path string) string {
	var cfg struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
	}
	if path == "" || Read(path, &cfg) != nil || cfg.Port <= 0 {
		return ""
	}
	return LocalAddr(cfg.Host, cfg.Port)
}

// AuthDir là thư mục máy chủ giữ tệp tài khoản, theo đúng quy tắc của nó
// (util.ResolveAuthDir và ba kho lưu trữ trong cmd/server/main.go của CPA 8.1.36).
//
// Đoán theo chỗ đặt config.yaml thì sai cả hai chiều: bỏ sót thư mục người vận hành khai,
// và đọc nhầm tài khoản của một CPA khác nằm cạnh.
func AuthDir(path string) (string, error) {
	// Ở chế độ Postgres, object hoặc git, máy chủ bỏ qua "auth-dir": tệp cấu hình nằm ở
	// <kho>/config/config.yaml còn tài khoản ở <kho>/auths.
	if thưMục := filepath.Dir(path); filepath.Base(thưMục) == "config" {
		kho := filepath.Dir(thưMục)
		switch filepath.Base(kho) {
		case "pgstore", "objectstore", "gitstore":
			return filepath.Join(kho, "auths"), nil
		}
	}
	var cfg struct {
		AuthDir string `yaml:"auth-dir"`
	}
	if err := Read(path, &cfg); err != nil {
		return "", err
	}
	khai := cfg.AuthDir
	if khai == "" {
		khai = "~/.cli-proxy-api"
	}
	đuôi, trongNhà := strings.CutPrefix(khai, "~")
	if !trongNhà {
		return filepath.Clean(khai), nil
	}
	nhà, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("tìm thư mục nhà cho auth-dir: %w", err)
	}
	return filepath.Join(nhà, filepath.FromSlash(strings.ReplaceAll(đuôi, "\\", "/"))), nil
}

// families là các họ khoá nhà cung cấp, theo đúng bảng v8KeyFamilies của máy
// chủ: tên khối khuôn cũ và tên nhóm dưới "api-keys" của khuôn mới.
var families = []struct{ old, current string }{
	{"gemini-api-key", "gemini"}, {"interactions-api-key", "interactions"},
	{"vertex-api-key", "vertex"}, {"codex-api-key", "codex"},
	{"claude-api-key", "claude"}, {"xai-api-key", "xai"}, {"meta-api-key", "meta"},
	{"openai-compatibility", "openai-compatibility"},
}

// moved là các khoá đơn plugin cần, đã dời vào một mục của khuôn mới.
var moved = []struct{ section, key, old string }{
	{"server", "host", "host"},
	{"server", "port", "port"},
	{"server", "tls", "tls"},
	{"access", "api-keys", "api-keys"},
	// CPA 8.1.2 (commit 85225381): internal/config/config_v8.go:84 ánh xạ
	// "force-model-prefix" <-> "routing.force-model-prefix" (sdk_config.go:85-88).
	{"routing", "force-model-prefix", "force-model-prefix"},
	{"oauth", "auth-dir", "auth-dir"},
}

// legacy đưa tài liệu về khuôn cũ theo đúng luật của máy chủ: giá trị ở khuôn
// mới THẮNG giá trị cùng nghĩa ở khuôn cũ, vì máy chủ xét sự có mặt chứ không
// xét giá trị rỗng.
func legacy(raw []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}, nil
	}
	root := resolve(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("tệp cấu hình không phải một ánh xạ")
	}
	// Ở khuôn mới "api-keys" là ánh xạ các họ nhà cung cấp; ở khuôn cũ nó là
	// danh sách khoá client. Phải gỡ nó TRƯỚC khi đặt lại khoá client.
	if upstream := value(root, "api-keys"); upstream != nil && upstream.Kind == yaml.MappingNode {
		remove(root, "api-keys")
		for _, f := range families {
			groups := value(upstream, f.current)
			if groups == nil {
				continue
			}
			keys, err := expandGroups(groups, f.current)
			if err != nil {
				return nil, err
			}
			set(root, f.old, keys)
		}
	}
	for _, m := range moved {
		if v := value(value(root, m.section), m.key); v != nil {
			set(root, m.old, v)
		}
	}
	return root, nil
}

// expandGroups dàn các nhóm của khuôn mới thành danh sách khuôn cũ, như
// expandV8Groups của máy chủ. Nhóm openai-compatibility giữ nguyên khối và đổi
// "keys" thành "api-key-entries". Các họ khác sinh một mục cho mỗi khoá: trường
// của nhóm (base-url và các trường dùng chung) đi trước, trường của khoá đè lên,
// và trường khoá mang null thì bỏ qua.
func expandGroups(groups *yaml.Node, family string) (*yaml.Node, error) {
	if groups.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("api-keys.%s phải là một danh sách", family)
	}
	out := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for i, raw := range groups.Content {
		group := resolve(raw)
		if group.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("api-keys.%s[%d] phải là một ánh xạ", family, i)
		}
		keys := value(group, "keys")
		if keys == nil || keys.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("api-keys.%s[%d].keys phải là một danh sách", family, i)
		}
		if family == "openai-compatibility" {
			item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for j := 0; j < len(group.Content); j += 2 {
				if group.Content[j].Value != "keys" {
					item.Content = append(item.Content, group.Content[j], group.Content[j+1])
				}
			}
			set(item, "api-key-entries", keys)
			out.Content = append(out.Content, item)
			continue
		}
		for _, rawKey := range keys.Content {
			key := resolve(rawKey)
			if key.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("api-keys.%s: mỗi khoá phải là một ánh xạ", family)
			}
			item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			for j := 0; j < len(group.Content); j += 2 {
				if name := group.Content[j].Value; name != "name" && name != "keys" {
					set(item, name, group.Content[j+1])
				}
			}
			for j := 0; j < len(key.Content); j += 2 {
				if key.Content[j+1].Tag != "!!null" {
					set(item, key.Content[j].Value, key.Content[j+1])
				}
			}
			out.Content = append(out.Content, item)
		}
	}
	return out, nil
}

// resolve đi qua nút bí danh (*neo) tới nút thật.
func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// value trả giá trị của một khoá trong ánh xạ, nil khi không có.
func value(m *yaml.Node, key string) *yaml.Node {
	m = resolve(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return resolve(m.Content[i+1])
		}
	}
	return nil
}

// set đặt giá trị của một khoá, thay giá trị cũ nếu đã có.
func set(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

// remove gỡ một khoá khỏi ánh xạ.
func remove(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}
