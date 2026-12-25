package sub

import (
	"encoding/base64"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/service"
	"github.com/skip2/go-qrcode"
)

type installLabels struct{ Lang, Servers, Rules, Copy, Copied, Confirm, Hint, Warning, Missing, Verify string }

var installLanguages = map[string]installLabels{
	"en":      {"en", "Add subscription", "Add configuration", "Copy URL", "URL copied", "I checked the server list", "Check the list in Shadowrocket and return here. Opening the app does not confirm import. For manual setup paste the first URL in Subscribe and the second in Config.", "Adding rules may change your active configuration. Check your current selection first. Keep both URLs private.", "No rules published.", "After adding the rules, check the selected file in Config and look for Config mode under Global Routing. Opening the app does not confirm activation."},
	"ru":      {"ru", "Добавить подписку", "Добавить конфигурацию", "Копировать адрес", "Адрес скопирован", "Список серверов проверен", "Проверьте список в Shadowrocket и вернитесь сюда. Открытие приложения не подтверждает импорт. Вручную вставьте первый адрес в Subscribe, второй в «Конфигурации».", "Добавление правил может сменить активную конфигурацию. Сначала проверьте текущий выбор. Храните обе ссылки в тайне.", "Правила не опубликованы.", "После добавления правил проверьте выбранный файл в разделе «Конфигурации» и режим «Конфигурация» в глобальной маршрутизации. Переход из браузера не подтверждает активацию."},
	"fa":      {"fa", "افزودن اشتراک", "افزودن پیکربندی", "کپی نشانی", "نشانی کپی شد", "فهرست سرورها را بررسی کردم", "فهرست را در Shadowrocket بررسی کنید و برگردید. باز شدن برنامه تأیید واردسازی نیست. نشانی اول در Subscribe و دومی در Config است.", "قوانین ممکن است پیکربندی فعال را تغییر دهند. ابتدا انتخاب فعلی را بررسی کنید. نشانی‌ها محرمانه هستند.", "قوانینی منتشر نشده است.", "پس از افزودن قوانین، فایل انتخابی را در Config و حالت Config را در Global Routing بررسی کنید. باز شدن برنامه تأیید فعال شدن نیست."},
	"vi":      {"vi", "Thêm đăng ký", "Thêm cấu hình", "Sao chép URL", "Đã sao chép URL", "Tôi đã kiểm tra danh sách máy chủ", "Kiểm tra danh sách trong Shadowrocket rồi quay lại. Mở ứng dụng chưa xác nhận nhập thành công. Dán URL đầu vào Subscribe và URL sau vào Config.", "Thêm quy tắc có thể đổi cấu hình đang dùng. Kiểm tra lựa chọn hiện tại trước. Giữ kín cả hai URL.", "Chưa có quy tắc.", "Sau khi thêm quy tắc, kiểm tra tệp đã chọn trong Config và chế độ Config trong Global Routing. Mở ứng dụng không xác nhận kích hoạt."},
	"zh-Hans": {"zh-Hans", "添加订阅", "添加配置", "复制地址", "已复制地址", "已检查节点列表", "请在 Shadowrocket 中检查节点列表后返回此页。打开应用不代表导入成功。手动添加时，第一个地址用于首页订阅，第二个用于配置。", "添加规则可能更改当前配置。请先确认当前选择。不要分享这两个地址。", "尚未发布规则。", "添加规则后，请在“配置”中检查选中的文件，并在“全局路由”中确认“配置”模式。打开应用不代表已生效。"},
	"zh-Hant": {"zh-Hant", "加入訂閱", "加入設定", "複製網址", "已複製網址", "已檢查節點清單", "請在 Shadowrocket 中檢查節點清單後回到此頁。開啟應用程式不表示匯入成功。手動加入時，第一個網址用於首頁訂閱，第二個用於設定。", "加入規則可能更改目前設定。請先確認目前選擇。請勿分享兩個網址。", "尚未發布規則。", "加入規則後，請在「設定」中檢查選取的檔案，並在「全域路由」中確認「設定」模式。開啟應用程式不代表已生效。"},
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
