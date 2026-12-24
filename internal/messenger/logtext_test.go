package messenger

import (
	"strings"
	"testing"
)

func TestLogTextHidesTokens(t *testing.T) {
	for text, want := range map[string]string{
		"/link github tok-SECRET":             "/link github [hidden]",
		"/link tok-SECRET a b":                "/link [hidden]",
		"/link":                               "/link",
		"/webhook https://x.y/a/b tok-SECRET": "/webhook [hidden]",
		"/webhook tok-SECRET":                 "/webhook [hidden]",
		"/status now":                         "/status now",
	} {
		f := strings.Fields(text)
		if got := LogText(Command{Name: f[0][1:], Args: f[1:]}, text); got != want {
			t.Errorf("%q logged as %q, want %q", text, got, want)
		}
	}
}
