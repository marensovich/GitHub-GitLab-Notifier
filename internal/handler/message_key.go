package handler

import (
	"fmt"
	"net/url"
	"strings"
)

// eventMessageKey includes the host so self-hosted platforms do not share
// keys with public installations that happen to use the same project path.
func eventMessageKey(source, repoURL, kind string, id int64) string {
	if id <= 0 {
		return ""
	}
	u, err := url.Parse(repoURL)
	if err != nil || u.Host == "" || u.Path == "" {
		return ""
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if source == "github" {
		path = strings.ToLower(path)
	}
	return fmt.Sprintf("%s:%s%s:%s:%d", source, strings.ToLower(u.Host), path, kind, id)
}
