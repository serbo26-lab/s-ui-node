package sub

import (
	"encoding/base64"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/skip2/go-qrcode"
)

type installLabels struct{ Lang, Servers, Rules, Confirm, Hint, Warning, Missing, Verify string }

var installLanguages = map[string]installLabels{
	"en":      {"en", "Add subscription", "Add configuration", "I checked the server list", "Add the subscription first, then the configuration.", "This may change your active configuration.", "No rules published.", "Select the new file in Config and set Global Routing to Config."},
	"ru":      {"ru", "Добавить подписку", "Добавить конфигурацию", "Список серверов проверен", "Сначала добавьте подписку, затем конфигурацию.", "Правила могут заменить активную конфигурацию.", "Правила не опубликованы.", "Выберите новый файл в «Конфигурациях» и режим «Конфигурация» в глобальной маршрутизации."},
	"fa":      {"fa", "افزودن اشتراک", "افزودن پیکربندی", "فهرست سرورها را بررسی کردم", "ابتدا اشتراک و سپس پیکربندی را اضافه کنید.", "این کار ممکن است پیکربندی فعال را تغییر دهد.", "قوانینی منتشر نشده است.", "فایل جدید و حالت Config را در Global Routing انتخاب کنید."},
	"vi":      {"vi", "Thêm đăng ký", "Thêm cấu hình", "Tôi đã kiểm tra danh sách máy chủ", "Thêm đăng ký trước, sau đó thêm cấu hình.", "Thao tác này có thể đổi cấu hình đang dùng.", "Chưa có quy tắc.", "Chọn tệp mới trong Config và chế độ Config trong Global Routing."},
	"zh-Hans": {"zh-Hans", "添加订阅", "添加配置", "已检查节点列表", "先添加订阅，再添加配置。", "此操作可能更改当前配置。", "尚未发布规则。", "在“配置”中选择新文件，并将“全局路由”设为“配置”。"},
	"zh-Hant": {"zh-Hant", "加入訂閱", "加入設定", "已檢查節點清單", "先加入訂閱，再加入設定。", "此操作可能更改目前設定。", "尚未發布規則。", "在「設定」中選擇新檔案，並將「全域路由」設為「設定」。"},
}

type installStep struct {
	Label, URL, QR string
	Rules          bool
}

func makeInstallStep(label, raw string, rules bool) installStep {
	step := installStep{Label: label, URL: raw, Rules: rules}
	if raw != "" {
		png, err := qrcode.Encode(raw, qrcode.Medium, 300)
		if err == nil {
			step.QR = base64.StdEncoding.EncodeToString(png)
		}
	}
	return step
}

type shadowrocketView struct {
	importView
	installLabels
	Steps            []installStep
	Encoded, Remarks string
}

// The common handler checks the catalog and client. Publication is a
// separate opt-in and is never controlled by the quick import switches.
func (s *SubHandler) shadowrocketView(page importView, client *model.Client) (shadowrocketView, error) {
	cfg, err := s.SettingService.ShadowrocketSettings()
	if err != nil || !cfg.Enabled || !srDocumentAllowed(client, cfg) {
		return shadowrocketView{}, errNoActiveSubscription
	}
	links := shadowrocketLinks(cfg, client)
	if links.Problem != "" {
		return shadowrocketView{}, errNoActiveSubscription
	}
	labels := installLanguages[page.Text.Lang]
	view := shadowrocketView{importView: page, installLabels: labels, Steps: []installStep{
		makeInstallStep(labels.Servers, links.Servers, false),
		makeInstallStep(labels.Rules, links.Rules, true),
	}}
	if page.Launch == service.ShadowrocketJune {
		view.Encoded = base64.StdEncoding.EncodeToString([]byte(links.Servers))
		view.Remarks = s.SubService.getClientHeaders(client)[2]
	}
	return view, nil
}
