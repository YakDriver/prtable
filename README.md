# prtable

`prtable` keeps these tables on a GitHub wiki up to date:

- **In process**, on one page: open PRs you wrote or are assigned to, with draft status, linked issues, test output, Copilot and human review, and unresolved review threads.
- **Merged**, at the top of another page: PRs that merged, newest first.
- **Issues** (optional), on the in-process page: open issues assigned to you in some repos, and every open issue in others.
- **PRs in my repos** (optional), on the in-process page: open PRs anyone opened in repos you own, such as contributors' and dependabot's.

You run it by hand. Each run reads the current state from GitHub, refreshes the generated columns, moves merged PRs to the merged table, adds new PRs, and pushes the wiki. If nothing changed, it pushes nothing.

## Requirements

- Go 1.26+
- [`gh`](https://cli.github.com), logged in (`gh auth login`). `prtable` uses its credentials for GitHub's API and `git` for the wiki push.
- A GitHub wiki you can push to. Create at least one page in the web UI first so the wiki's git repo exists.

## Setup

```sh
go build -o prtable .   # in a clone of this repo; put the binary on your PATH
prtable -init        # writes ~/.config/prtable/config.hcl
$EDITOR ~/.config/prtable/config.hcl   # set wiki.url at minimum
prtable -dry-run     # shows the wiki diff without pushing
prtable              # pushes
```

`-init` writes every setting with its default and a comment explaining it. Delete what you don't need to change. See [`starter.hcl`](starter.hcl).

## Config file location

The first of these that applies:

1. `-config path/to/file.hcl`
2. `$PRTABLE_CONFIG`
3. `./prtable.hcl`
4. `$XDG_CONFIG_HOME/prtable/config.hcl`, or `~/.config/prtable/config.hcl` if `XDG_CONFIG_HOME` isn't set

Unknown or misspelled settings are errors, so a typo can't be silently ignored.

## What you edit vs. what's generated

| Column | Source |
|---|---|
| Memory jogger (text before the PR link) | Yours. New rows start from the PR title (see `display.jog_*`). |
| Desc | Yours. New rows start as ❔. |
| Depends On | Yours. New rows are guessed from `detect.depends_on`. Links to merged PRs are struck through automatically. |
| Draft 🚧, Closes, Tests, Review, Fix Up | Regenerated every run. |
| Row order | Yours. New rows go after the PR they depend on, or at the end. |

`prtable` only rewrites text between its `<!-- prtable:... -->` markers, which are invisible on the rendered page. The rest of both pages is untouched. On the first run it adds the markers: under `wiki.open_heading` if the open page has that heading (adopting a hand-built table there), otherwise at the top of the page.

## Issues

The issues table is off until you list repos in the `issues` block:

```hcl
issues {
  assigned_repos = ["hashicorp/*"]             # only issues assigned to you
  all_repos      = ["YakDriver/*"]             # every open issue
}
```

`assigned_repos` takes globs. `all_repos` takes exact `owner/name`, which becomes a `repo:` search, or `owner/*`, which becomes a `user:` search covering every repo the owner has, including ones created later. Other globs are errors, since search has none. A repo in both lists gets every issue.

The table has three columns. The memory jogger before the issue link is yours, like on PRs. Assignees and PRs (open PRs that close the issue on merge) are regenerated. An issue that closes, or stops matching the config (for example, you're unassigned), leaves the table. It doesn't move to the merged page. `search.include_private` and `search.extra_query` apply to issue searches too, and closing PRs in private repos are left out of the PRs column unless `include_private` is on.

If an issue search matches more than GitHub search returns (1,000 results), `prtable` stops with an error instead of dropping the rows it didn't see. If you empty both lists, the next run removes the generated table and leaves the heading for you to delete.

On the first run with issues configured, the table goes under `issues.heading` (default `## Issues`) if the open page has that heading, otherwise right after the PR table.

## PRs in my repos

The in-process table only finds PRs tied to you by `search.roles`, so a contributor's or dependabot's PR in your own repo doesn't show up there. The watch table lists those. It's off until you list repos:

```hcl
watch {
  repos = ["YakDriver/*"]
}
```

`repos` takes `owner/*` (a `user:` search) or an exact `owner/name` (a `repo:` search), like `issues.all_repos`.

The table has four columns: the PR (a shortened title tagged with its repo, 🚧 if draft), its author, the date it was opened, and its checks (✅ passing, ❌ failing, ⏳ pending, — none). Rows are newest first, so stale bot PRs sink to the bottom. Forks and old repos are included. PRs already in the in-process table aren't repeated.

Nothing in the table is yours to edit: it's rebuilt every run. A PR that closes or merges leaves the table and doesn't move to the merged page. `search.include_private`, `search.exclude_repos`, and `search.extra_query` apply; `search.include_repos` doesn't. As with issues, a search that matches more than GitHub returns is an error, and emptying `repos` removes the generated table and leaves the heading.

On the first run, the table goes under `watch.heading` (default `## PRs in my repos`) if the open page has that heading, otherwise right after the issues table, or after the PR table if there's no issues table.

## Example: a Terraform provider maintainer

```hcl
wiki {
  url         = "https://github.com/me/notes.wiki.git"
  merged_page = "Done.md"
}

search {
  include_repos = ["hashicorp/*"]
}

display {
  default_repo = "hashicorp/terraform-provider-aws"
  jog_strip    = "(?i)^(?:[rd]/|new (?:resource|data source):\\s*)"
}

detect {
  acceptance_output = ["--- PASS: TestAcc", "(?s)(?:TF_ACC=1|make testacc).*\\bPASS\\b"]
}
```

## Privacy

Wikis on public repos are public. By default `prtable` skips PRs in private repos (`search.include_private = false`) so their titles aren't published.

## Development

`make ci` runs the same checks as CI: build, gofmt, `go fix`, `go mod tidy`, vet, and tests. `make help` lists every target, including `make fmt`, `make fix`, and `make tidy` to apply fixes.
