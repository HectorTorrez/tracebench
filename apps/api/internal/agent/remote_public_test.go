package agent

import "testing"

func TestCheckPublic(t *testing.T) {
	blocked := []string{
		"127.0.0.1:443",
		"10.0.0.1:80",
		"172.16.0.1:443",
		"192.168.1.1:80",
		"169.254.169.254:80",
		"100.64.0.1:443",
		"0.0.0.0:80",
		"[::1]:443",
		"[fc00::1]:443",
		"[fe80::1]:443",
		"[::ffff:127.0.0.1]:443",
		"[::ffff:169.254.169.254]:80",
		"not-an-address",
	}
	for _, addr := range blocked {
		if err := checkPublic(addr); err == nil {
			t.Errorf("checkPublic(%q) = nil, want error", addr)
		}
	}
	allowed := []string{
		"93.184.216.34:443",
		"1.1.1.1:443",
		"[2606:2800:220:1:248:1893:25c8:1946]:443",
	}
	for _, addr := range allowed {
		if err := checkPublic(addr); err != nil {
			t.Errorf("checkPublic(%q) = %v, want nil", addr, err)
		}
	}
}
