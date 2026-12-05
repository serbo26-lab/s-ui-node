package sub

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"path/filepath"
	"testing"
)

func TestConstructorCompatibilityMatrix(t *testing.T) {
	if err := database.InitDB(filepath.Join(t.TempDir(), "matrix.db")); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	templates := []string{
		basicClashConfig,
		"mode: rule\nproxy-groups:\n  - {name: Choice, type: select, proxies: [all, DIRECT]}\nrules: ['MATCH,Choice']\n",
		"mode: rule\nproxy-groups:\n  - {name: Auto, type: url-test, filter: '(?i)NL|DE', url: 'https://example.invalid/test', interval: 60}\n  - {name: Proxy, type: select, proxies: [Auto, DIRECT]}\nrules: ['MATCH,Proxy']\n",
		"mode: rule\nproxies:\n  - {name: static, type: socks5, server: 192.0.2.9, port: 1080}\nproxy-groups:\n  - {name: TCP, type: select, proxies: [static, all]}\n  - {name: UDP, type: fallback, proxies: [all], url: 'https://example.invalid/test'}\n  - {name: Main, type: select, proxies: [TCP, UDP]}\nrules: ['NETWORK,udp,UDP','MATCH,TCP']\ncustom-key: {unknown: true}\n",
		"mode: rule\nproxy-groups:\n  - {name: G, type: select, proxies: [DIRECT]}\nrule-providers:\n  local: {type: inline, behavior: domain, payload: ['example.invalid']}\nsub-rules:\n  nested: ['RULE-SET,local,G','MATCH,DIRECT']\nrules: ['SUB-RULE,(NETWORK,tcp),nested','MATCH,G']\n",
	}
	fixture := `[
 {"type":"vless","tag":"NL TCP","server":"192.0.2.1","server_port":443,"uuid":"00000000-0000-4000-8000-000000000001","tls":{"enabled":true,"server_name":"example.invalid"},"transport":{"type":"ws","path":"/fixture"}},
 {"type":"hysteria2","tag":"DE UDP","server":"192.0.2.2","server_port":443,"password":"fixture","tls":{"enabled":true,"server_name":"example.invalid"}},
 {"type":"anytls","tag":"FI TLS","server":"192.0.2.3","server_port":443,"password":"fixture","tls":{"enabled":true,"server_name":"example.invalid"}}
 ]`
	for mask := 0; mask < 8; mask++ {
		for i, key := range []string{"subClashNoDefGrp", "subClashSprtAll", "subClashUdp"} {
			if err := db.Where("key = ?", key).Assign(model.Setting{Value: fmt.Sprint(mask&(1<<i) != 0)}).FirstOrCreate(&model.Setting{Key: key}).Error; err != nil {
				t.Fatal(err)
			}
		}
		for i, template := range templates {
			var outbounds []map[string]interface{}
			if err := json.Unmarshal([]byte(fixture), &outbounds); err != nil {
				t.Fatal(err)
			}
			value, err := (&ClashService{}).ConvertToClashMeta(&outbounds, template)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Printf("CLASH-MATRIX %d/%d %x\n", mask, i, sha256.Sum256([]byte(value)))
		}
	}
}
