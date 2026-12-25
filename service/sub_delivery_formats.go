package service

import "github.com/alireza0/s-ui/database/model"

// DeliveryFormats reports native subscription formats independently of the
// installation page catalog. A misconfigured experimental format must not
// disable any of the existing formats.
func (s *SettingService) DeliveryFormats() []string {
	formats := []string{model.SubscriptionPlain, model.SubscriptionHapp, model.SubscriptionClash, model.SubscriptionJSON}
	if cfg, err := s.ShadowrocketSettings(); err == nil && cfg.Enabled {
		formats = append(formats, model.SubscriptionShadowrocket)
	}
	return formats
}
