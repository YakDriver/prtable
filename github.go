package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// prFragment is the set of fields every query fetches, so a PR found by
// search and a PR found by URL lookup carry the same data.
const prFragment = `
fragment pr on PullRequest {
  number title url isDraft state mergedAt closedAt body
  repository { nameWithOwner isPrivate }
  author { login }
  reviews(last: 50) { nodes { author { login } body } }
  reviewThreads(first: 100) { totalCount nodes { isResolved } }
}`

type actor struct{ Login string }

// issueFragment is what the issues table needs. closedByPullRequestsReferences
// is the set of open PRs that will close the issue on merge. Only the first
// page is fetched; totalCount says how many were left out.
const issueFragment = `
fragment issue on Issue {
  number title url
  repository { nameWithOwner isPrivate }
  assignees(first: 20) { nodes { login } }
  closedByPullRequestsReferences(first: 10, includeClosedPrs: false) {
    totalCount
    nodes { number url repository { nameWithOwner isPrivate } }
  }
}`

// prRef is a closing PR as issueFragment fetches it.
type prRef struct {
	Number     int
	URL        string
	Repository struct {
		NameWithOwner string
		IsPrivate     bool
	}
}

// issue mirrors issueFragment.
type issue struct {
	Number     int
	Title      string
	URL        string
	Repository struct {
		NameWithOwner string
		IsPrivate     bool
	}
	Assignees struct{ Nodes []actor }

	ClosedByPullRequestsReferences struct {
		TotalCount int
		Nodes      []prRef
	}
}

func (i *issue) assignedTo(login string) bool {
	return slices.ContainsFunc(i.Assignees.Nodes, func(a actor) bool { return strings.EqualFold(a.Login, login) })
}

// watchFragment is what the watch table needs: less than prFragment, plus
// when the PR was opened and the combined check state of its last commit.
// statusCheckRollup is null when the commit has no checks.
const watchFragment = `
fragment watched on PullRequest {
  title url isDraft createdAt
  repository { nameWithOwner isPrivate }
  author { login }
  commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
}`

// watchedPR mirrors watchFragment.
type watchedPR struct {
	Title      string
	URL        string
	IsDraft    bool
	CreatedAt  string
	Repository struct {
		NameWithOwner string
		IsPrivate     bool
	}
	Author  actor // empty for a deleted account
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct{ State string }
			}
		}
	}
}

// checkState is the head commit's combined check state (SUCCESS, FAILURE,
// ERROR, PENDING, EXPECTED), or "" if it has no checks.
func (p *watchedPR) checkState() string {
	n := p.Commits.Nodes
	if len(n) == 0 || n[0].Commit.StatusCheckRollup == nil {
		return ""
	}
	return n[0].Commit.StatusCheckRollup.State
}

// pullRequest mirrors prFragment. encoding/json matches field names
// case-insensitively, so no struct tags are needed.
type pullRequest struct {
	Number     int
	Title      string
	URL        string
	IsDraft    bool
	State      string // OPEN, CLOSED, MERGED
	MergedAt   string
	ClosedAt   string
	Body       string
	Repository struct {
		NameWithOwner string
		IsPrivate     bool
	}
	Author  actor
	Reviews struct {
		Nodes []struct {
			Author actor
			Body   string
		}
	}
	ReviewThreads struct {
		TotalCount int
		Nodes      []struct{ IsResolved bool }
	}
}

func (p *pullRequest) endedAt() string {
	if p.MergedAt != "" {
		return p.MergedAt
	}
	return p.ClosedAt
}

func (p *pullRequest) unresolvedThreads() int {
	n := 0
	for _, t := range p.ReviewThreads.Nodes {
		if !t.IsResolved {
			n++
		}
	}
	return n
}

// github talks to GitHub through the gh CLI, reusing its authentication.
type github struct {
	cache map[string]*pullRequest // by URL; nil value means "not a PR"
}

func newGitHub() *github {
	return &github{cache: map[string]*pullRequest{}}
}

func (g *github) graphql(query string, vars map[string]string, out any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for k, v := range vars {
		args = append(args, "-f", k+"="+v)
	}
	cmd := exec.Command("gh", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()

	var resp struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if jerr := json.Unmarshal(b, &resp); jerr != nil {
		if err != nil {
			return fmt.Errorf("gh api graphql: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return fmt.Errorf("decoding gh output: %w", jerr)
	}
	if len(resp.Errors) > 0 {
		msgs := make([]string, len(resp.Errors))
		for i, e := range resp.Errors {
			msgs[i] = e.Message
		}
		return fmt.Errorf("graphql: %s", strings.Join(msgs, "; "))
	}
	if err != nil {
		return fmt.Errorf("gh api graphql: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return json.Unmarshal(resp.Data, out)
}

func (g *github) login() (string, error) {
	var data struct{ Viewer actor }
	if err := g.graphql(`query { viewer { login } }`, nil, &data); err != nil {
		return "", err
	}
	return data.Viewer.Login, nil
}

// search returns every PR matching q, following pagination.
func (g *github) search(q string) ([]*pullRequest, error) {
	all, _, err := searchAll(g, q, "pr", prFragment, func(p *pullRequest) string { return p.URL })
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		g.cache[p.URL] = p
	}
	return all, nil
}

// searchIssues returns every issue matching q, following pagination. Rows
// missing from the result are dropped from the table, so an incomplete
// result (GitHub search stops at 1,000) is an error rather than a partial
// list.
func (g *github) searchIssues(q string) ([]*issue, error) {
	all, total, err := searchAll(g, q, "issue", issueFragment, func(i *issue) string { return i.URL })
	if err != nil {
		return nil, err
	}
	if err := checkComplete(q, len(all), total, "issues.all_repos or issues.assigned_repos"); err != nil {
		return nil, err
	}
	return all, nil
}

// searchWatched returns every PR matching q for the watch table. Like
// searchIssues, an incomplete result is an error.
func (g *github) searchWatched(q string) ([]*watchedPR, error) {
	all, total, err := searchAll(g, q, "watched", watchFragment, func(p *watchedPR) string { return p.URL })
	if err != nil {
		return nil, err
	}
	if err := checkComplete(q, len(all), total, "watch.repos"); err != nil {
		return nil, err
	}
	return all, nil
}

// checkComplete fails a search that matched more than it returned. narrow
// names the settings to change.
func checkComplete(q string, got, total int, narrow string) error {
	if got < total {
		return fmt.Errorf("search %q returned %d of %d results (GitHub search stops at 1,000); narrow %s", q, got, total, narrow)
	}
	return nil
}

// searchAll runs a search whose nodes are spread from fragment, following
// pagination, and returns the nodes with GitHub's count of matches. Nodes of
// another type decode empty, so those without a URL are dropped.
func searchAll[T any](g *github, q, fragment, fragmentSrc string, url func(*T) string) ([]*T, int, error) {
	query := `query($q: String!, $after: String) {
  search(query: $q, type: ISSUE, first: 50, after: $after) {
    issueCount
    pageInfo { hasNextPage endCursor }
    nodes { ...` + fragment + ` }
  }
}` + fragmentSrc

	var all []*T
	after := ""
	for {
		vars := map[string]string{"q": q}
		if after != "" {
			vars["after"] = after
		}
		var data struct {
			Search struct {
				IssueCount int
				PageInfo   struct {
					HasNextPage bool
					EndCursor   string
				}
				Nodes []*T
			}
		}
		if err := g.graphql(query, vars, &data); err != nil {
			return nil, 0, fmt.Errorf("search %q: %w", q, err)
		}
		for _, n := range data.Search.Nodes {
			if n != nil && url(n) != "" {
				all = append(all, n)
			}
		}
		if !data.Search.PageInfo.HasNextPage {
			return all, data.Search.IssueCount, nil
		}
		after = data.Search.PageInfo.EndCursor
	}
}

// lookup fetches a single PR by URL. It returns nil, nil if the URL does not
// resolve to a pull request.
func (g *github) lookup(url string) (*pullRequest, error) {
	if p, ok := g.cache[url]; ok {
		return p, nil
	}
	query := `query($u: URI!) { resource(url: $u) { ...pr } }` + prFragment
	var data struct{ Resource *pullRequest }
	if err := g.graphql(query, map[string]string{"u": url}, &data); err != nil {
		return nil, fmt.Errorf("lookup %s: %w", url, err)
	}
	p := data.Resource
	if p != nil && p.URL == "" {
		p = nil
	}
	g.cache[url] = p
	return p, nil
}
