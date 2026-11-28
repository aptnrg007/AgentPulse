package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/gitrepo"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/security"
)

const diffTimeout = 10 * time.Second

type (
	diffPart struct {
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
	}
	diffResponse struct {
		// Reason says why there is nothing to show.
		Reason string `json:"reason,omitempty"`
		Root   string `json:"root,omitempty"`
		Start  string `json:"start,omitempty"`
		End    string `json:"end,omitempty"`
		// Committed is what changed between the two commits.
		Committed *diffPart `json:"committed,omitempty"`
		// Working is what is uncommitted now, which may include later edits.
		Working       *diffPart `json:"working,omitempty"`
		WorkingReason string    `json:"working_reason,omitempty"`
		Untracked     []string  `json:"untracked"`
		// Omitted lists sensitive files whose changes are not shown.
		Omitted []string `json:"omitted"`
	}
)

// diff compares the repository of a session. It is computed on request, redacted
// and never stored.
func (a *API) diff(r *http.Request) (any, error) {
	s, err := a.DB.GetSession(r.Context(), r.PathValue("id"), a.filter())
	if err != nil {
		return nil, err
	}
	out := diffResponse{Untracked: []string{}, Omitted: []string{}}
	if s.GitRoot == "" || s.GitHeadStart == "" {
		out.Reason = "No commit was recorded when this session started: it was not in a git repository with a commit, " +
			"or recording began part way through."
		return out, nil
	}
	out.Root, out.Start, out.End = s.GitRoot, s.GitHeadStart, s.GitHeadEnd
	if info, err := os.Stat(s.GitRoot); err != nil || !info.IsDir() {
		out.Reason = "The repository is no longer at " + s.GitRoot + "."
		return out, nil
	}
	engine, err := security.Load(a.Home)
	if engine == nil {
		return nil, err // without the rules, sensitive files could be shown
	}
	userDir, _ := os.UserHomeDir()
	clean := func(p gitrepo.Part) *diffPart {
		text, omitted := redactDiff(p.Text, func(file string) bool {
			return engine.Sensitive(file, s.GitRoot, userDir)
		})
		for _, f := range omitted {
			if !slices.Contains(out.Omitted, f) {
				out.Omitted = append(out.Omitted, f)
			}
		}
		return &diffPart{Text: text, Truncated: p.Truncated}
	}

	ctx, cancel := context.WithTimeout(r.Context(), diffTimeout)
	defer cancel()
	if s.GitHeadEnd != "" && s.GitHeadEnd != s.GitHeadStart {
		committed, err := gitrepo.Between(ctx, s.GitRoot, s.GitHeadStart, s.GitHeadEnd)
		if err != nil {
			a.Log.Warn("diff", "error", err.Error())
			out.Reason = "git could not compare the recorded commits; they may no longer exist."
		} else {
			out.Committed = clean(committed)
		}
	}
	working, untracked, err := gitrepo.Uncommitted(ctx, s.GitRoot)
	switch {
	case errors.Is(err, gitrepo.ErrFilters):
		out.WorkingReason = err.Error()
	case err != nil:
		a.Log.Warn("diff", "error", err.Error())
		out.WorkingReason = "git could not read the working tree."
	default:
		out.Working = clean(working)
		out.Untracked = append(out.Untracked, untracked...)
	}
	return out, nil
}

// redactDiff drops the changes of sensitive files, redacts the rest, and
// returns the files dropped.
func redactDiff(text string, sensitive func(string) bool) (string, []string) {
	var out strings.Builder
	var omitted []string
	const header = "diff --git "
	for text != "" {
		section := text
		if next := strings.Index(text, "\n"+header); next >= 0 {
			section = text[:next+1]
		}
		text = text[len(section):]

		names := fileNames(section)
		switch i := slices.IndexFunc(names, sensitive); {
		case !strings.HasPrefix(section, header) || len(names) == 0:
			// A name git had to quote cannot be checked, so it is not shown.
			omitted = append(omitted, "a file with an unusual name")
		case i >= 0:
			omitted = append(omitted, names[i])
		default:
			redacted, _ := privacy.Redact(section)
			out.WriteString(redacted)
		}
	}
	return out.String(), omitted
}

// fileNames reads the old and new names from a diff section's header.
func fileNames(section string) []string {
	first, rest, _ := strings.Cut(section, "\n")
	pair, ok := strings.CutPrefix(first, "diff --git a/")
	at := strings.LastIndex(pair, " b/")
	if !ok || at < 0 {
		return nil
	}
	names := []string{pair[:at], pair[at+len(" b/"):]}
	for _, line := range strings.Split(rest, "\n") {
		if strings.HasPrefix(line, "@@") {
			break
		}
		for _, prefix := range []string{"rename from ", "rename to ", "copy from ", "copy to "} {
			if name, ok := strings.CutPrefix(line, prefix); ok {
				names = append(names, name)
			}
		}
	}
	return names
}
