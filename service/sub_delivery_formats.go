package service

// DeliveryFormats reports native subscription formats independently of the
// installation page catalog. A misconfigured experimental format must not
// disable any of the existing formats.
func (s *SettingService) DeliveryFormats() []string {
	formats := []string{"plain", "json", "clash", "happ"}
	if cfg, err := s.ShadowrocketSettings(); err == nil && cfg.Enabled {
		formats = append(formats, ShadowrocketApp)
	}
	return formats
}
