package ir

import (
	"fmt"
	"strings"
	"testing"
)

// A hypothetical authoring adapter supplies seconds to the actual compiler.
// Deliberately multiply before checking to see which mistakes survive.
func TestWaitMinutes(t *testing.T) {
	for _, tc := range []struct {
		minutes      int64
		narrow, wide bool
	}{
		{0, false, false}, {1440, true, true}, {1441, false, false},
		{1<<30 + 5, true, false}, {1<<62 + 5, true, true},
	} {
		for _, conversion := range []struct {
			bits     int
			seconds  int64
			accepted bool
		}{
			{32, int64(int32(tc.minutes) * 60), tc.narrow},
			{64, tc.minutes * 60, tc.wide},
		} {
			raw := fmt.Sprintf(`{"version":2,"name":"Minutes","input":"Decision","entry":{"to":"retry"},"budget":2,"types":{"Decision":{"record":{"event":"string"}}},"nodes":[
 {"id":"retry","kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":%d,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Decision"}]}`, conversion.seconds)
			_, err := Compile([]byte(raw), Registry{})
			valid := tc.minutes >= 1 && tc.minutes <= 86400/60
			t.Logf("minutes=%d valid=%t bits=%d seconds=%d compile=%t", tc.minutes, valid, conversion.bits, conversion.seconds, err == nil)
			if (err == nil) != conversion.accepted || err != nil && !strings.Contains(err.Error(), "timeoutSeconds 1..86400") || !valid && err == nil && conversion.seconds != 300 {
				t.Fatal(err, conversion)
			}
		}
	}
}
