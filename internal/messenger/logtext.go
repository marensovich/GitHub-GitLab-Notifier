package messenger

import "strings"

// LogText is the text of a command as logs may show it: the tokens given to
// /link and /webhook are left out, wherever they were typed.
func LogText(c Command, text string) string {
	if len(c.Args) == 0 || c.Name != "link" && c.Name != "webhook" {
		return text
	}
	if p := strings.ToLower(c.Args[0]); c.Name == "link" && (p == "github" || p == "gitlab") {
		return "/link " + p + " [hidden]"
	}
	return "/" + c.Name + " [hidden]"
}
