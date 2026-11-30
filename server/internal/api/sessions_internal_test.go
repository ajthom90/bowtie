package api

import "testing"

func TestDescribeUserAgent(t *testing.T) {
	for _, tc := range []struct{ ua, want string }{
		{"", ""},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome on Mac"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge on Windows"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox on Linux"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari on iPhone"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0 Mobile/15E148 Safari/604.1", "Chrome on iPhone"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome on Android"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari on Mac"},
		{"okhttp/4.12.0", "Android app"},
		{"Bowtie/12 CFNetwork/1568.200.51 Darwin/24.1.0", "Apple app"},
		{"Roku/DVP-14.0 (14.0.0.4183-46)", "Roku"},
		{"curl/8.5.0", ""},
	} {
		if got := describeUserAgent(tc.ua); got != tc.want {
			t.Errorf("describeUserAgent(%q) = %q, want %q", tc.ua, got, tc.want)
		}
	}
}

func TestCleanDeviceName(t *testing.T) {
	if got := cleanDeviceName("  Living \n Room\tTV  "); got != "Living Room TV" {
		t.Fatalf("got %q", got)
	}
	long := ""
	for i := 0; i < 70; i++ {
		long += "é"
	}
	if got := []rune(cleanDeviceName(long)); len(got) != maxDeviceNameLen {
		t.Fatalf("len = %d", len(got))
	}
}
