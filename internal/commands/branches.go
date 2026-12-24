package commands

import (
	"html"
	"strings"

	"GitHub-GitLab-Notifier/internal/branches"
	"GitHub-GitLab-Notifier/internal/i18n"
	"GitHub-GitLab-Notifier/storage"
)

// branches shows or changes which branches of a repository the chat gets.
func (c *Core) branches(r *request) {
	lang := r.lang
	if len(r.cmd.Args) < 1 {
		c.reply(r, i18n.T(lang, i18n.MsgBranchesUsage), nil)
		return
	}
	repo, err := c.subscription(r, r.cmd.Args[0])
	if err != nil {
		c.failConnect(r, err)
		return
	}
	if repo == nil {
		c.reply(r, i18n.Tf(lang, i18n.MsgDisconnectNotFound, html.EscapeString(r.cmd.Args[0])), nil)
		return
	}
	patterns := r.cmd.Args[1:]
	if len(patterns) == 0 {
		filters, err := c.store.BranchFilters(repo.ID)
		if err != nil {
			c.failConnect(r, err)
			return
		}
		c.reply(r, i18n.Tf(lang, i18n.MsgBranchesShow, html.EscapeString(repo.URL), branchList(lang, filters[r.dest.ID])), nil)
		return
	}
	filter, ok := branches.Parse(patterns)
	if !ok {
		c.reply(r, i18n.Tf(lang, i18n.MsgBranchesInvalid, html.EscapeString(cutText(strings.Join(patterns, " "), 200))), nil)
		return
	}
	if ok, err := c.store.SetBranchFilter(repo.ID, r.dest.ID, filter); err != nil {
		c.failConnect(r, err)
		return
	} else if !ok { // disconnected meanwhile
		c.reply(r, i18n.Tf(lang, i18n.MsgDisconnectNotFound, html.EscapeString(r.cmd.Args[0])), nil)
		return
	}
	c.reply(r, i18n.Tf(lang, i18n.MsgBranchesSaved, html.EscapeString(repo.URL), branchList(lang, filter)), nil)
}

// subscription finds a repository the chat is subscribed to, nil if none.
func (c *Core) subscription(r *request, url string) (*storage.Repo, error) {
	if r.dest == nil {
		return nil, nil
	}
	repo, err := c.store.FindRepo(url)
	if err != nil || repo == nil || !c.subscribed(r.dest.ID, repo.ID) {
		return nil, err
	}
	return repo, nil
}

// branchList shows a filter as HTML.
func branchList(lang i18n.Lang, filter string) string {
	included, excluded := branches.Split(filter)
	list := i18n.T(lang, i18n.MsgBranchesAll)
	if len(included) > 0 {
		list = html.EscapeString(strings.Join(included, ", "))
	}
	if len(excluded) > 0 {
		list += i18n.Tf(lang, i18n.MsgBranchesExcept, html.EscapeString(strings.Join(excluded, ", ")))
	}
	return list
}

// cutText shortens s to n characters.
func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
