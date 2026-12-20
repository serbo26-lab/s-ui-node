package service

import "testing"

func TestFinalSubscriptionURI(t *testing.T) {
	settingTestDB(t)
	s := SettingService{}
	for _, tc := range []struct{ host, domain, port, cert, explicit, want string }{
		{"host.test", "", "80", "", "", "http://host.test/custom/"},
		{"host.test", "sub.test", "443", "cert", "", "https://sub.test/custom/"},
		{"192.0.2.1", "", "443", "", "", "http://192.0.2.1:443/custom/"},
		{"[2001:db8::1]", "", "80", "cert", "", "https://[2001:db8::1]:80/custom/"},
		{"host.test", "2001:db8::1", "2096", "cert", "", "https://[2001:db8::1]:2096/custom/"},
		{"2001:db8::1", "", "443", "cert", "", "https://[2001:db8::1]/custom/"},
		{"host.test", "", "443", "cert", "https://explicit.test:443/x", "https://explicit.test:443/x"},
	} {
		for k, v := range map[string]string{"subDomain": tc.domain, "subPort": tc.port, "subKeyFile": tc.cert, "subCertFile": tc.cert, "subPath": "/custom/", "subURI": tc.explicit} {
			if err := s.setString(k, v); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.GetFinalSubURI(tc.host)
		if err != nil || got != tc.want {
			t.Errorf("got %q %v, want %q", got, err, tc.want)
		}
	}
}
