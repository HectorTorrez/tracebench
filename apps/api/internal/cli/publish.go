package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"tracebench/internal/project"
	"tracebench/internal/store"
	"tracebench/internal/trace"
)

type publishResponse struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	Version     int    `json:"version"`
	VersionID   int64  `json:"versionId"`
	URL         string `json:"url"`
	ShareToken  string `json:"shareToken,omitempty"`
	ShareURL    string `json:"shareUrl,omitempty"`
	Passed      int    `json:"passed"`
	Failed      int    `json:"failed"`
	Total       int    `json:"total"`
}

func validatePublishURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", misused("--publish must be a URL like %s", defaultServer)
	}
	if ip, err := netip.ParseAddr(u.Hostname()); u.Scheme == "http" && u.Hostname() != "localhost" && (err != nil || !ip.Unmap().IsLoopback()) {
		return "", misused("%s must start with https://, or anyone on the way could read your token", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

func safeMarkdownURL(raw string) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, " \t\r\n()") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func detectRunMeta(getenv func(string) string) *store.RunMeta {
	branch := cmp.Or(getenv("GITHUB_HEAD_REF"), getenv("GITHUB_REF_NAME"), getenv("CI_COMMIT_REF_NAME"))
	commit := cmp.Or(getenv("GITHUB_SHA"), getenv("CI_COMMIT_SHA"))
	pr := cmp.Or(getenv("GITHUB_PR_NUMBER"), getenv("CI_MERGE_REQUEST_IID"))
	if pr == "" {
		if ref := getenv("GITHUB_REF"); strings.HasPrefix(ref, "refs/pull/") {
			parts := strings.Split(ref, "/")
			if len(parts) >= 3 {
				pr = parts[2]
			}
		}
	}
	author := cmp.Or(getenv("GITHUB_ACTOR"), getenv("GITLAB_USER_LOGIN"))
	ciURL := getenv("CI_JOB_URL")
	if ciURL == "" {
		if srv, repo, runID := getenv("GITHUB_SERVER_URL"), getenv("GITHUB_REPOSITORY"), getenv("GITHUB_RUN_ID"); srv != "" && repo != "" && runID != "" {
			ciURL = fmt.Sprintf("%s/%s/actions/runs/%s", strings.TrimRight(srv, "/"), repo, runID)
		}
	}
	if branch == "" {
		branch = gitOutput("rev-parse", "--abbrev-ref", "HEAD")
		if branch == "HEAD" {
			branch = ""
		}
	}
	if commit == "" {
		commit = gitOutput("rev-parse", "--short=8", "HEAD")
	} else if len(commit) > 12 {
		commit = commit[:8]
	}
	source := "cli"
	if ciURL != "" || getenv("CI") != "" || getenv("GITHUB_ACTIONS") != "" {
		source = "ci"
	}
	return &store.RunMeta{
		Branch: branch,
		Commit: commit,
		PR:     pr,
		Author: author,
		CIURL:  ciURL,
		Source: source,
	}
}

func gitOutput(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func publishRun(ctx context.Context, baseURL, token string, p project.Project, traces []*trace.Trace, meta *store.RunMeta, createShare bool) (publishResponse, error) {
	payload := map[string]any{
		"project":     p,
		"prompt":      p.Prompt,
		"traces":      traces,
		"meta":        meta,
		"createShare": createShare,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return publishResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/ci/publish", bytes.NewReader(body))
	if err != nil {
		return publishResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return publishResponse{}, broken("can't publish to %s: %w", baseURL, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return publishResponse{}, broken("publish response from %s was cut off", baseURL)
	}
	var out publishResponse
	if err := readAnswer(res.StatusCode, data, &out); err != nil {
		return publishResponse{}, broken("publish to %s failed: %w", baseURL, err)
	}
	return out, nil
}

func (r results) writeMarkdown(w io.Writer, meta *store.RunMeta) error {
	status := "Passed"
	icon := "✅"
	if r.failed() {
		status = "Failed"
		icon = "❌"
	}
	fmt.Fprintf(w, "## %s TraceBench Eval Report — %s\n\n", icon, status)
	var metaParts []string
	if meta != nil {
		if meta.PR != "" {
			metaParts = append(metaParts, fmt.Sprintf("PR `#%s`", oneLine(meta.PR)))
		}
		if meta.Branch != "" {
			metaParts = append(metaParts, fmt.Sprintf("Branch `%s`", oneLine(meta.Branch)))
		}
		if meta.Commit != "" {
			metaParts = append(metaParts, fmt.Sprintf("Commit `%s`", oneLine(meta.Commit)))
		}
		if safeMarkdownURL(meta.CIURL) {
			metaParts = append(metaParts, fmt.Sprintf("[CI Run](%s)", meta.CIURL))
		}
	}
	if len(metaParts) > 0 {
		fmt.Fprintf(w, "%s\n\n", strings.Join(metaParts, " · "))
	}

	fmt.Fprintln(w, "| Project | Model | Passed | Regressed | Avg Time | Cost | Link |")
	fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- | --- |")
	for _, p := range r.Projects {
		var dur, cost float64
		var attempts int
		unknown := false
		for _, c := range p.Cases {
			dur += c.DurationMs
			attempts += max(c.Attempts, 1)
			cost += c.CostUSD
			unknown = unknown || c.CostUnknown
		}
		avg := 0.0
		if attempts > 0 {
			avg = dur / float64(attempts)
		}
		timeStr := fmt.Sprintf("%.0f ms", avg)
		if avg >= 1000 {
			timeStr = fmt.Sprintf("%.2f s", avg/1000)
		}
		costStr := fmt.Sprintf("$%.4f", cost)
		if unknown && cost > 0 {
			costStr = fmt.Sprintf(">=$%.4f", cost)
		} else if unknown {
			costStr = "–"
		}
		link := "–"
		if p.ShareURL != "" {
			link = fmt.Sprintf("[View report](%s)", p.ShareURL)
		} else if p.ReportURL != "" {
			link = fmt.Sprintf("[Open](%s)", p.ReportURL)
		}
		fmt.Fprintf(w, "| %s | `%s` | %d/%d | %d | %s | %s | %s |\n",
			oneLine(p.Project), oneLine(p.Model), p.Passed, len(p.Cases), p.failures(), timeStr, costStr, link)
	}

	var failures []string
	for _, p := range r.Projects {
		for _, c := range p.Cases {
			if !c.fails() {
				continue
			}
			var reasons []string
			for _, k := range c.Checks {
				if !k.Pass {
					reasons = append(reasons, fmt.Sprintf("%s: `%s`", oneLine(k.Label), oneLine(k.Got)))
				}
			}
			failures = append(failures, fmt.Sprintf("- **%s / %s** (`%s`): %s", oneLine(p.Project), oneLine(c.Title), oneLine(p.Model), strings.Join(reasons, "; ")))
		}
	}
	if len(failures) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "### Failing tests")
		for _, line := range failures {
			fmt.Fprintln(w, line)
		}
	}
	return nil
}
