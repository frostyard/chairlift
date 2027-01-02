# Spec: Problems page sources, validation, dismiss store and log marker

This contract governs what ChairLift's Problems page (ADR-0015) reads, how
it validates each value, what it shows, what it writes, and the log line it
prints when it is built. Consumers: the Problems domain and page of the
command center — `internal/views/problems.go` (the loads, the log marker,
dismiss and `Summary`, which the Overview and the status bar show),
`internal/views/problems_reporting.go` (consent, sends and the Report dialog)
and `internal/views/problems_view.go` (the problem cards and the reporting
card) — the pure package `internal/problems`, the presentation in
`internal/views/pageview/problems.go` and `problems_card.go`, the dismiss
decision in `internal/views/actionmsg/problems.go`, the e2e test, and the
opt-in sender (`internal/reporting`), which calls `problems.BuildPayload`. Nothing is
sent until the user turns reporting on; what is sent is
[problem-reporting.md](problem-reporting.md).

## Interface

### Sources

| Source | Read by | Limit | Absent or failing |
| --- | --- | --- | --- |
| `/var/lib/snosi-health/problems.json` (format 1, snosi ADR-0029) | `problems.ReadSystem` | 1 MiB (`MaxProblemsBytes`) | see the outcomes below |
| `/var/lib/snosi-health/details.json` (format 1, mode 0640 root:sudo) | `readDetails`, only for system items | 4 MiB (`MaxDetailsBytes`) | missing or EACCES: no details, no error; other failure: a log line, no details |
| `coredumpctl --json=short --no-pager --since=-90d` | `problems.RunCoredumpctl`, `ParseCoredumps` | 10 s (`CommandTimeout`); 4 MiB of output, then killed; 4 KiB of stderr | not installed, or "No coredumps found" (exit 1): an empty list; output at the cap or another failure: a log line |
| User journal, S8 records | `journalctl --no-pager -q -o json --all --user --since=@<now − 90 days> -n 500 MESSAGE_ID=8915bdd215c84cbab0c31c05a1a33e7e` (`problems.JournalArgs`, std `problems.Read`'s arguments), run by `readJournal`; the output goes to std `problems.ParseJSON` | 10 s; 8 MiB of output (`MaxJournalOutput`), then killed; 4 KiB of stderr | failure: a log line; at the cap: the complete lines before it are parsed and 1 log line says so |

Each command runs in its own process group (`execStream`). At the output
cap, and when the 10-second timeout ends, the whole group gets SIGKILL, so a
descendant that inherited stdout or stderr dies too; ChairLift closes its end
of stdout before it waits, waits exactly once, and `WaitDelay` (2 s) bounds
the wait for a descendant that left the group.

ChairLift MUST NOT call std's `problems.Read` (v0.4.0): it keeps all of
journalctl's output in memory, and 500 entries do not bound bytes. No
`--output-fields` is passed: std's `Validate` must see every `FROSTYARD_*`
field to drop a record with an unregistered one.

The two paths are constants (`problems.ProblemsPath`,
`problems.DetailsPath`); no configuration key changes them.

### problems.json outcomes (`problems.SourceOutcome`)

| Outcome | When | System section shows |
| --- | --- | --- |
| `SourceMissing` (the zero value) | the file does not exist | 1 status card: "No system check results yet" |
| `SourceUnreadable` | opening or reading fails (permission, I/O, a directory) | 1 status card: "System checks could not be read", "See the log for details." |
| `SourceMalformed` | not 1 JSON object, `format` is not 1, `schema` is not `frostyard.problem/1`, `problems` is not a list, or larger than 1 MiB | the same card as `SourceUnreadable`; ChairLift records the coded error `problems.source_invalid` |
| `SourceOK` | the file was parsed | its items; with none, "No problems found" and "Last checked <when>" from `generated` |

A missing file does not tell ChairLift whether the checks are installed or
have run. If the system group is enabled and the outcome is not `SourceOK`,
Overview does not show an all-clear, and the status bar omits a zero count.

Unknown top-level keys are ignored. `generated` that is not RFC 3339 gives
"Last check time unknown". `image.id`, `image.version` and `client` may be
`null`.

### Items (`problems.Item`)

| Origin | ID | Group |
| --- | --- | --- |
| `OriginSystem` | the file's `id` (`^[0-9a-f]{16}$`) | System |
| `OriginUserCrash` | `crash-` + 16 hex digits of sha256(exe path, signal); grouped local cards have a separate display ID from the basename and signal number | Apps |
| `OriginAppRecord` | `app-` + 16 hex digits of sha256(the grouping key) | Apps |

Each list is sorted newest last time first and holds at most 200 items
(`MaxItems`).

### Dismiss store

`$XDG_STATE_HOME/chairlift/problems-seen.json`, else
`$HOME/.local/state/chairlift/problems-seen.json` (only absolute values
count):

```json
{"format": 1, "dismissed": {"27d5ac0722e592bf": "2026-11-05T04:00:00Z"}}
```

### Dry-run fixture hook

`CHAIRLIFT_PROBLEMS_FIXTURES=<absolute folder>` with `--dry-run`: the page
reads `problems.json`, `details.json`, `coredumps.json` (coredumpctl's JSON
output) and `journal.json` (journalctl `-o json` output, through std's
`problems.ParseJSON`) from the folder and runs no command. A missing fixture
file is an empty source.

### Log marker

After a load published the problems, on the UI thread
(`Problems.loadProblems`, through `Env.Post`), the page logs exactly 1 line
from `problems.BuiltMarker`:

```text
problems: page built system=<system items> apps=<shown app items> source=<missing|unreadable|malformed|ok|disabled>
```

`system` counts undismissed source items before presentation filters, so the
routine disk unlock does not change the readiness marker. `source=disabled`
when the system group is off. With both data groups off
`Problems.Start` logs the line at once with `system=0 apps=0
source=disabled`.

## Rules

1. A problems.json entry is dropped and counted (`SystemFile.Dropped`, a log
   line) when it is not an object, its `id` fails `^[0-9a-f]{16}$`, its
   `kind` fails `^[a-z][a-z0-9_]{0,63}$`, or `first_seen` or `last_seen` is
   not RFC 3339.
2. A `kind` that passes rule 1 but is not 1 of the 9 v1 kinds is shown as
   "An unknown problem was recorded" with the kind name and is never
   reportable.
3. Every detail value is checked against the v1 rules of its kind: type
   (the JSON token type: a number or boolean given as JSON text, such as
   `"retries": "1"`, fails; so do a textual `format`, `occurrences`,
   `reportable` or `secure`, and a textual coredumpctl `time`, `uid` or
   `sig`),
   enum, pattern, `shipped` exactly `true`, `retries` 0 to 10, frames 1 to
   32 of at most 160 characters, `location` at most 128 characters, and the
   S8 rules (class `error` needs `code` and has no frames or location; class
   `panic` has no `code`; runtime `go` has no location; runtime `rust` has
   no frames). A field that fails is shown with its text, marked not valid
   with a reason, and has no value. A field that no rule names is shown and
   is not valid. A missing required field is listed as "not recorded".
4. `Reportable` is true only when the file's `reportable` is `true`, every
   field passed rule 3, no required field is missing, `week` matches the v1
   pattern, and the envelope is valid (`image.id` in the closed enum,
   `image.version` `^[0-9]{14}$`, `secure` a boolean). User items take the
   problems.json envelope; without a valid one they are not reportable.
5. A user crash is reportable only when its path starts with `/usr/`, is
   clean, and its basename matches the v1 `exe` pattern; the payload holds
   the basename. Signal numbers map 4 `SIGILL`, 5 `SIGTRAP`, 6 `SIGABRT`,
   7 `SIGBUS`, 8 `SIGFPE`, 11 `SIGSEGV`, 31 `SIGSYS`, anything else `other`.
   Entries of another UID are dropped. A clean absolute executable path
   outside `/usr` groups by basename and signal number. The card counts the
   crashes from all undismissed full-path members and shows their earliest
   and latest times and their program folders. Grouping happens before the
   display cap. Programs under `/usr` and unidentifiable paths keep the
   existing full-path and v1 signal grouping. Local groups are not reportable.
6. App records are the records that std's reader accepted (it drops forged
   ones; the count goes to a log line only). They are grouped by app ID,
   version, class, code, and the first 3 frames or the location; the newest
   record gives the detail, `MESSAGE`, `_COMM` and the unit. Each item is
   checked by rule 3 again.
7. Merge: a system `crash` item and a user crash item with the same exe
   basename and signal, where a time of the user item lies in
   [`first_seen` − 1 minute, `last_seen` + 1 minute], show once: the user
   item in the Apps group. This comparison still uses the capped full-path
   crash list and v1 signals, before presentation grouping or dismissal.
8. details.json, `MESSAGE`, paths and trusted journald fields are local
   display text. They appear in the open problem card and in "Copy details"
   (`problems.DetailsText`), never in a payload. Each message is cut to 1024
   characters, at most 5 messages; display text has control characters
   replaced.
9. `BuildPayload(item, reportID, client)` returns `ErrNotReportable` for an
   item that is not reportable, an error for a report ID that is not a
   lowercase UUIDv4 or a client that fails the v1 client pattern, and else a
   `frostyard.problem/1` document under 8 KB with only validated schema
   fields. `NewReportID` uses `crypto/rand`.
10. Dismiss writes by a temporary file and a rename, file mode 0600, folder
    mode 0700, at most 1000 IDs. Single **Dismiss** and **Dismiss group**
    record the later of now and the card's last time; the oldest dismissals
    go first at the limit. A local crash card takes one ID for its program
    name and signal number, regardless of how many folders it lists.
    **Dismiss N shown** records one ID and last time per confirmed card in
    one write. If the batch would exceed the limit, it fails without dropping
    any previous dismissal. A failed write leaves all cards in place and
    shows an error. A member is hidden if its last time is not after the
    recorded time of its group or its full-path dismissal. Old `other` IDs
    for signals outside the v1 enum still apply per path. A later crash can
    show the group again. An ungrouped item is hidden only while its last
    time is not after the recorded time.
    A load that overlaps a successful dismissal also hides the covered
    occurrences when it publishes, including from future automatic sends.
11. Under `--dry-run`, no dismissal action writes or hides anything.
    Each shows a preview toast and logs the action it would take.
12. The fixture hook is ignored, with 1 log line, without `--dry-run` or
    with a path that is not absolute (`problems.DecideFixtures`).
13. `internal/problems` imports no network package (`net`, `net/...`,
    `crypto/tls`), directly or through a dependency.
14. ChairLift records its own coded errors only with the codes of
    `internal/selfreport` (`config.load_failed`, `problems.source_invalid`,
    `firstrun.complete_failed`, `updex.results_unreadable`), each at 1 real
    error path, and its panics with `RecoverPanic` deferred in `main`. A
    version that is not a release semver writes nothing.

### Presentation

The page (`problems_view.go`) shows the problem lists on the left and the
reporting card beside them; with both data groups off the reporting card
stands alone. The card text is built in `internal/views/pageview`. The page header's subtitle is
`ProblemsSubtitle`, and its reload button (and the palette's "Reload
problems") runs `Problems.Reload`. While the window is open with the system
group enabled, ChairLift checks the file metadata every five seconds on a
worker. A changed, new or removed results file triggers the existing list
load without the manual reload announcement or an automatic report send.
A poll does not start a second load while one is in progress. The app list
does not have its own poll; use **Reload problems** to reread it on demand.

A `tpm_unlock` record is left out of presentation only when its valid
`outcome` is `ok_after_retry`, its valid `tpm_rc` is `PCR_CHANGED`, and its
`retries` is a valid JSON integer from 0 through 9. It gets no card and does
not contribute to the page, Overview, badge, status-bar or reload-announcement
counts, or to the attention count. Every other record stays as before. This
presentation filter does not remove the record from the loaded inventory, the
readiness marker or report candidates.

**Filter problems** above the lists matches case-insensitive words in the
problem name, kind and details. Clearing the field restores all undismissed
cards except the routine disk unlock above; the text filter does not change
report candidates, source statuses, or the problem count outside the lists.
**Dismiss N shown** counts the matching
cards in its section only, including their visible summaries when their
details are closed. A folder match selects its whole crash card; dismissing
that card covers the group through its latest displayed crash. The section
button asks for confirmation with Cancel focused. Confirming or canceling
returns keyboard focus to **Filter problems**. If the counted set changes
before confirmation, or a dismissal ID is shared with an uncounted row, it
dismisses nothing.

Each data group is a section: a header with its icon, its title and note
(`ProblemsSystemSection`/`ProblemsSystemSectionNote`,
`ProblemsAppsSection`/`ProblemsAppsSectionNote`) and its status notes
(`ProblemsSystemNotes`, `ProblemsAppsNotes`: "Last checked <when>" and the
count of hidden dismissed problems), then "Loading…" before the first load, 1
status card when `ProblemsSystemStatus`/`ProblemsAppsStatus` has a row for
the outcome, or 1 card per problem. A problem card is a button
(`ui.ButtonBase`, so the keyboard and screen readers reach it) whose header
shows the kind's icon, the title and subtitle of `ProblemCardText` ("<subject>
· last seen <when>"), and a count pill ("once" or "<n> times") toned by
`ProblemSeverity`. A grouped crash puts its count in the subtitle so it is
part of the button's accessible description. Opening a card shows the hint
and the rows of
`ProblemDetails` (the recorded values and what this computer adds, selectable,
in a monospace font on the kit's code face), "First seen <when>", and the
actions **Copy details**
(`problems.DetailsText` on the window's clipboard), **Report…**
(`ReportButtonLabel`, or a disabled **Sent**, `ReportedLabel`, after a send
this run), and **Dismiss**. A grouped crash shows its local folders in a
keyboard-scrollable, read-only text area and offers **Dismiss group** instead.
An `integrity_error` describes a kernel storage
or verification report. The subsystem is the collector's classification,
not proof that the signed system image differs from the files on disk.

The palette also offers "Turn problem reports on/off" while the reporting
group is on and, in Auto mode, "Send pending reports".

Reload announces its start and, after publishing, the undismissed count
excluding the routine disk unlock but before the text filter. Opening a
problem reads its “What it means” explanation, not recorded values or log text. Startup and redraws do not repeat these
announcements.

### Reporting card

The card shows reporting off until the first load read the consent file on a
worker goroutine and published it; until then its switch and mode control are
disabled and their handlers ignore every change. This table is the phase-2
replacement of phase 1's single promise row ("Problem reports stay on this
computer"), which must not come back:

| Control | Text (`internal/views/pageview`) | Behaviour |
| --- | --- | --- |
| Header | `ReportingCardTitle` ("Problem reports") with `ReportingDescription(consent)`: "Off: nothing leaves this computer.", "On: Ask each time." / "On: Send automatically.", or the stale-format text "The report format changed. Turn reporting on to agree again."; `ReportingEndpointInvalid` instead when the configured endpoint is not valid | — |
| "Send problem reports" | `ReportingSwitchTitle` | A switch showing `Consent.Allows()`; a change goes through `actionmsg.ReportingConsent` and outside dry run writes the consent with `reporting.SaveConsent` on the UI thread ([problem-reporting.md](problem-reporting.md)); in a dry run the card says choices are not saved |
| "When a problem is found" | `ReportingModeTitle` over 2 segments, `ReportingModeAsk` ("Ask each time") and `ReportingModeAuto` ("Send automatically") | Enabled only while reporting is on. The second segment moves to a new row if the two choices do not fit side by side. |
| Limits | `ReportingLimits()`: at most 20 reports a day, each problem once a week, plus one weekly count | — |
| "Send pending reports" | `ReportingSendPending` | Shows in Auto mode only; runs `reporting.Run` now, disabled with its reason while it cannot (loading, not Auto mode, an invalid endpoint, not a release build, a run going) |
| "Weekly count" | `ReportingCountRow`: "Weekly count" with `Review…` | Shows in Ask mode while this ISO week's count was not sent; `Review…` opens the same Report dialog for the count |
| "What is sent" | Shared inline summary (`views.ReportingPrivacy`): report contents, weekly count and exclusions | Each paragraph takes keyboard focus. **Read the full privacy notice online** is a separate link to `https://frostyard.org/privacy/problem-reports/`. |
| Sent reports | `ReportingSentSummary` ("No reports have been sent.", "1 report sent", "<n> reports sent") over `SentRows(state, loc)`: the send date and the kind's title, the `report_id` below; newest first, at most 50 | A collapsible list (only the summary while nothing was sent), disabled while reporting is off |

A problem card has a **Report…** button when the reporting group is on and
`pageview.ReportOffered(item, allowed, state)` is true: reporting is allowed
with a valid endpoint, the item is reportable, its kind is not `crash`, and
its week was not sent. The button builds the report on a worker goroutine
(`reporting.ForItem`) and opens the Report dialog: a modal with the
problem's title, `ReportSummary(kind)`, and the report's `Text()` in a
monospace, selectable box that scrolls both ways, with Cancel and Send. Send
takes `actionmsg.Report(dryRun, kind)`: a dry run logs `[DRY-RUN] would send
report <kind>` and toasts a preview; a live send calls `reporting.SendReport`
with the same `Report` value on a worker goroutine, marks the card "Sent" and
adds the entry to the sent list on success, and shows an error toast on
failure.

In Auto mode, after startup or a manual reload published the problems and
when the consent allows it, the page calls `reporting.Run` on a worker
goroutine (pace 7 s) and refreshes the sent list on the UI thread. Under
`--dry-run` `Run` logs its previews.

## Derived artifacts

| Artifact | Derivation |
| --- | --- |
| `internal/problems/testdata/schema/v1.json` and `examples/` | Byte copies of core `docs/specs/schemas/problem-report/` at commit `f1b62e0692adc1da6050c6f4733814f06b7476c6`; the sha256 is pinned |
| The enums, patterns and allowlist in `internal/problems/schema.go` | Compared with the vendored `v1.json` by `TestEnumsMatchSchema` and `TestPatternsMatchSchema` |
| The hints in `internal/problems/hints.go` | 1 hint for every value of the hinted enums of `v1.json` and every known code (`TestEveryEnumValueHasAHint`, `TestEveryKnownCodeHasAHint`) |
| `test/e2e/testdata/problems/` | The snosi-health fixture and the user fixtures of `internal/problems/testdata/` |

## References

- Rationale: [ADR-0015](../adr/0015-problems-page-and-opt-in-reporting.md),
  [core ADR-0069](https://github.com/frostyard/core/blob/main/docs/adr/0069-report-problems-local-first-opt-in-with-one-sender-per-host.md)
- Contract of the values: [core spec problem-report.md](https://github.com/frostyard/core/blob/main/docs/specs/problem-report.md)
- Context: [design/overview.md — Problems page](../design/overview.md#problems-page)
