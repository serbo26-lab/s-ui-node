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
			got := fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
			if got != clashBaseline[mask][i] {
				t.Fatalf("subscription changed for flags %d template %d: %s", mask, i, got)
			}
		}
	}
}

// Golden output from the unchanged S-UI 1.6.10 fork generator (310275e).
var clashBaseline = [8][5]string{
	{"544bf48d453ba42c7d758545c2621a7e6ca0f68eed238acebb5d8891d91dd66e", "e4423f241729e13f49c5caa9bd4e08a772946e8cdc8e4606314597e88c0c7dca", "a8f5aa73efe943b5d265cef407460d4c15c848d14be0bee104425791dcc2ce31", "8651f3e776db1a28a03e4bd9b38b8f2017ed133124e114c86290ec995b5f9e7e", "68baa7a828ec8f18626c03a60573445f4696eaae42863affe5ed2f08bf54c870"},
	{"a780a34544566fc5aed689a8af53c6de8c24adf084ea40350dc7f8a3120576e8", "5fc03fde8473f5a609eb67b4fb866a14fe6aa16cbaf1f5090e611d56b4d56464", "e22b24e303ba9963cb1c1a1b3394a3725d9a8870ff0317cd81a1aa27c7ac5c32", "e5332dab29253f4c55203fe012d5a06bb3dc2cc4f78fce7a1e0687f47065f032", "1aad2f3caa8444a2aaf48a7631728a07e1fffa61a9cfded5711bbaaa7aafdfe7"},
	{"544bf48d453ba42c7d758545c2621a7e6ca0f68eed238acebb5d8891d91dd66e", "53a57730904537a214bdc5a56adb98effda30863c45da9dace214cddea11d951", "a8f5aa73efe943b5d265cef407460d4c15c848d14be0bee104425791dcc2ce31", "a6ab798773a290d0ceb91b0bfaabb0e40eeec1cc2d5b8085107df96bd65fc7e2", "68baa7a828ec8f18626c03a60573445f4696eaae42863affe5ed2f08bf54c870"},
	{"a780a34544566fc5aed689a8af53c6de8c24adf084ea40350dc7f8a3120576e8", "290962c79901d567fae1a50ed66a5a400c67019c529d6580117ad8c84ccf4f34", "e22b24e303ba9963cb1c1a1b3394a3725d9a8870ff0317cd81a1aa27c7ac5c32", "29bde246368d8070d7550277d2acdc521beb30f8aa1bfc4cf5d138180c0eeab8", "1aad2f3caa8444a2aaf48a7631728a07e1fffa61a9cfded5711bbaaa7aafdfe7"},
	{"a2a33984f95e10f1caaf0f1780577e465c8b56f60570bb9cb5d9ac322a848b13", "9974f176ea49f56441d3c04d21b564154a2da88de71359e7a060c4222d998cd1", "409249b373caeefa591773bb4b25c13b87abe7456746e988665d9fe89b1dff94", "73c5ab10e6735483a7b8b28d6aa078709f8af754f3fcc4e970399d7788ff5e21", "7388df12a6d41ed2dee78eb897396dc2e63a4d5535ab97f1879f62c7f4b1969c"},
	{"b382f31275e1e890c24fc2566552c708841c183738077748ccce8eaa6e084c22", "15786d8955ca7b8ed7c36d050a2da9e781f27890b97a8835352b50e3da4a0068", "b95f03feeedb64e0883a7bad4f01a77a301685854c2f202fa4e1e17278190e6f", "23705a3937dcb005e89b431468c809aab6c5e44bc90e249155a389e0b1b6b28c", "d36e9e74f5f1e1ecb0e20ee28307ce978a777745986cc066476898eb823c10f0"},
	{"a2a33984f95e10f1caaf0f1780577e465c8b56f60570bb9cb5d9ac322a848b13", "5a1ae37e58bdbead23989ac6a2d89d45f651daf721b07806831bcb0546f13731", "409249b373caeefa591773bb4b25c13b87abe7456746e988665d9fe89b1dff94", "318c8f19ab74b46bb98019d773960af7afe6d33c48357f026fec4fd9fd671b6e", "7388df12a6d41ed2dee78eb897396dc2e63a4d5535ab97f1879f62c7f4b1969c"},
	{"b382f31275e1e890c24fc2566552c708841c183738077748ccce8eaa6e084c22", "32fbc567e625e038b178124fe8f7e349a115e0c6f8a309dd725aa1bfca02e38b", "b95f03feeedb64e0883a7bad4f01a77a301685854c2f202fa4e1e17278190e6f", "86c222d98bb737a35da82ff69edbd0046ef73e3407da674185e56fb74ed7a69f", "d36e9e74f5f1e1ecb0e20ee28307ce978a777745986cc066476898eb823c10f0"},
}
