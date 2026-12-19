// Package policy holds the project charter (.ship/charter.json), the command policy and the risk floor.
package policy

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const CharterSchema = "ship.charter/1"

// Check is a named command the engine runs to prove "done".
type Check struct {
	Name     string `json:"name"`
	Command  string `json:"command"`
	Cwd      string `json:"cwd,omitempty"` // relative to repo root
	TimeoutS int    `json:"timeout_s,omitempty"`
}

// Budgets bound one work item.
type Budgets struct {
	MaxRuns         int `json:"max_runs"`
	MaxSameFailure  int `json:"max_same_failure"`
	DefaultTimeoutS int `json:"default_timeout_s"`
	MaxTimeoutS     int `json:"max_timeout_s"`
	IdleTimeoutS    int `json:"idle_timeout_s"`
	MaxOutputMB     int `json:"max_output_mb"`
}

// Charter is the project's rulebook. Only the user edits it.
type Charter struct {
	Schema      string   `json:"schema"`
	DoneChecks  []Check  `json:"done_checks"`
	ExtraInputs []string `json:"extra_inputs,omitempty"`
	EnvKeys     []string `json:"env_keys,omitempty"`
	Sensitive   []string `json:"sensitive"`
	// Scratch globs name untracked notes that never enter a snapshot, so saving them can't
	// void proof or a review. Absent means DefaultScratch; [] means none.
	Scratch      []string `json:"scratch"`
	SecretsAllow []string `json:"secrets_allow,omitempty"`
	Budgets      Budgets  `json:"budgets"`
	// Team configures parallel Builders (M3). Absent means the defaults.
	Team Team `json:"team,omitzero"`
	// Review turns the independent Reviewer on or off for standard-risk work (0.3.1).
	// Absent means off. Sensitive work needs a review (or the owner's waiver) either way,
	// and an explicit Review-mode item always runs one.
	Review string `json:"review,omitempty"`
	// Brief turns the builder brief on or off (0.3.2). Absent means on (0.3.5).
	Brief string `json:"brief,omitempty"`
	// UI lists globs of UI files; a task writing one gets the UI brief (0.3.5).
	UI []string `json:"ui,omitempty"`
	// Integrity is "normal" (default) or "strict" (0.3.6): strict refuses a Builder report
	// that changed a test file after its RED (unless Risks names it) and a finish without
	// disclosures.
	Integrity string `json:"integrity,omitempty"`
	// Preset picks the spec health preset (0.3.6): "auto" or absent detects the stack, a
	// preset name forces it, "none" turns the floor off.
	Preset string `json:"preset,omitempty"`
	// Spec holds spec-intake options (0.3.5).
	Spec struct {
		PauseBetweenParts bool   `json:"pause_between_parts,omitempty"`
		Commit            string `json:"commit,omitempty"` // 0.3.6: "branch" (default) or "off"
		Runner            string `json:"runner,omitempty"` // 0.3.6: "pump" (default) or "lead"
	} `json:"spec,omitzero"`
	Conduct struct {
		FixAttempts *int `json:"fix_attempts,omitempty"` // automatic fix steps per failure point, 0-2, default 1
		MaxParallel *int `json:"max_parallel,omitempty"` // Builders the headless runner starts at once, 1 to team.max_builders, default 1
	} `json:"conduct,omitzero"`
}

// Strict reports whether integrity is "strict".
func (c Charter) Strict() bool { return c.Integrity == "strict" }

// SpecCommit is "branch" (default: parts are committed to a ship branch) or "off".
func (c Charter) SpecCommit() string { return cmp.Or(c.Spec.Commit, "branch") }

// SpecRunner is "pump" (default: a script calls ship_next) or "lead".
func (c Charter) SpecRunner() string { return cmp.Or(c.Spec.Runner, "pump") }

// FixAttempts is the automatic fix steps per failure point (default 1).
func (c Charter) FixAttempts() int {
	if c.Conduct.FixAttempts == nil {
		return 1
	}
	return *c.Conduct.FixAttempts
}

// MaxParallel is how many agents the headless runner starts at once (default 1).
func (c Charter) MaxParallel() int {
	if c.Conduct.MaxParallel == nil {
		return 1
	}
	return *c.Conduct.MaxParallel
}

// BriefOn reports whether Builders (and a solo Lead's plan result) get the builder brief.
func (c Charter) BriefOn() bool { return c.Brief != "off" }

// ReviewOn reports whether standard-risk work needs an independent review to be VERIFIED.
func (c Charter) ReviewOn() bool { return c.Review == "on" }

// Team configures parallel Builders. Zero values mean the defaults.
type Team struct {
	Parallel           string   `json:"parallel,omitempty"`      // "auto" (default), "on" or "off" (0.3.6: auto decides per part)
	BuilderModel       string   `json:"builder_model,omitempty"` // "auto" (default), "inherit" or "flash" (0.3.6)
	MaxBuilders        int      `json:"max_builders,omitempty"`
	BuilderDeadlineMin int      `json:"builder_deadline_min,omitempty"`
	HeartbeatMin       int      `json:"heartbeat_min,omitempty"`
	ShareDirs          []string `json:"share_dirs,omitempty"`
}

// Team defaults and the hard ceiling on Builders at once.
const (
	DefaultMaxBuilders     = 2
	CeilingMaxBuilders     = 3
	DefaultBuilderDeadline = 20
	DefaultHeartbeat       = 10
)

// DefaultShareDirs are linked into Builder worktrees when they exist in the checkout.
var DefaultShareDirs = []string{"node_modules", ".venv", "venv"}

// ParallelMode is "auto" (the default), "on" or "off".
func (t Team) ParallelMode() string {
	if t.Parallel == "" {
		return "auto"
	}
	return t.Parallel
}

// BuilderModelMode is "auto" (the default), "inherit" or "flash".
func (t Team) BuilderModelMode() string {
	if t.BuilderModel == "" {
		return "auto"
	}
	return t.BuilderModel
}

// Off reports whether parallel Builders are turned off.
func (t Team) Off() bool { return t.Parallel == "off" }

// Builders is the effective number of Builders at once.
func (t Team) Builders() int {
	switch {
	case t.MaxBuilders <= 0:
		return DefaultMaxBuilders
	case t.MaxBuilders > CeilingMaxBuilders:
		return CeilingMaxBuilders
	}
	return t.MaxBuilders
}

// DeadlineMin is the effective Builder deadline in minutes.
func (t Team) DeadlineMin() int {
	if t.BuilderDeadlineMin <= 0 {
		return DefaultBuilderDeadline
	}
	return t.BuilderDeadlineMin
}

// HeartbeatMinutes is the effective heartbeat in minutes.
func (t Team) HeartbeatMinutes() int {
	if t.HeartbeatMin <= 0 {
		return DefaultHeartbeat
	}
	return t.HeartbeatMin
}

// Shared is the effective list of directories linked into Builder worktrees.
func (t Team) Shared() []string {
	if t.ShareDirs == nil {
		return DefaultShareDirs
	}
	return t.ShareDirs
}

// DefaultScratch are untracked paths left out of snapshots.
var DefaultScratch = []string{"notes/**", "scratch/**", "**/*.notes.md"}

// DefaultSensitive are globs that raise risk to Sensitive.
var DefaultSensitive = []string{
	"**/auth/**", "**/*auth*.*", "**/*permission*", "**/*secret*", "**/payments/**", "**/billing/**",
	"**/migrations/**", ".github/workflows/**", ".gitlab-ci.yml", ".ship/**", "**/.env*",
}

// DefaultBudgets are the M1 defaults.
var DefaultBudgets = Budgets{MaxRuns: 80, MaxSameFailure: 3, DefaultTimeoutS: 600, MaxTimeoutS: 3600, IdleTimeoutS: 300, MaxOutputMB: 16}

// Path is where the charter lives in a repo.
func Path(root string) string { return filepath.Join(root, ".ship", "charter.json") }

// Load reads the charter, filling defaults. A missing charter yields defaults and exists=false.
func Load(root string) (Charter, bool, error) {
	c := Charter{Schema: CharterSchema}
	b, err := os.ReadFile(Path(root))
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, false, err
	}
	c, err = Parse(b)
	return c, exists, err
}

// Parse applies the same defaults to working files and historical Git blobs.
func Parse(b []byte) (Charter, error) {
	c := Charter{Schema: CharterSchema}
	if b != nil {
		var raw map[string]json.RawMessage
		if json.Unmarshal(b, &raw) == nil {
			for _, k := range []string{"brief", "review"} {
				if v, ok := raw[k]; ok && len(v) > 0 && v[0] != '"' {
					return c, errors.New(`.ship/charter.json "` + k + `" must be the string "on" or "off" (not true/false)`)
				}
			}
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return c, errors.New(".ship/charter.json is not valid JSON: " + err.Error())
		}
		if c.Schema != CharterSchema {
			return c, errors.New("unsupported .ship/charter.json schema")
		}
		if c.Review != "" && c.Review != "on" && c.Review != "off" {
			return c, errors.New(`.ship/charter.json "review" must be "on" or "off"`)
		}
		if p := c.Team.Parallel; p != "" && p != "on" && p != "auto" && p != "off" {
			return c, errors.New(`.ship/charter.json team.parallel must be "on", "auto" or "off"`)
		}
		if m := c.Team.BuilderModel; m != "" && m != "auto" && m != "inherit" && m != "flash" {
			return c, errors.New(`.ship/charter.json team.builder_model must be "auto", "inherit" or "flash"`)
		}
		if c.Integrity != "" && c.Integrity != "normal" && c.Integrity != "strict" {
			return c, errors.New(`.ship/charter.json "integrity" must be "normal" or "strict"`)
		}
		if c.Brief != "" && c.Brief != "on" && c.Brief != "off" {
			return c, errors.New(`.ship/charter.json "brief" must be "on" or "off"`)
		}
		if v, r, f := c.Spec.Commit, c.Spec.Runner, c.Conduct.FixAttempts; (v != "" && v != "branch" && v != "off") || (r != "" && r != "pump" && r != "lead") || (f != nil && (*f < 0 || *f > 2)) {
			return c, errors.New(`.ship/charter.json: spec.commit is "branch" or "off", spec.runner is "pump" or "lead", conduct.fix_attempts is 0 to 2`)
		}
		if m := c.Conduct.MaxParallel; m != nil && (*m < 1 || *m > c.Team.Builders()) {
			return c, fmt.Errorf(".ship/charter.json: conduct.max_parallel is 1 to team.max_builders (%d)", c.Team.Builders())
		}
	}
	if c.Sensitive == nil {
		c.Sensitive = DefaultSensitive
	}
	if c.Scratch == nil {
		c.Scratch = DefaultScratch
	}
	d := DefaultBudgets
	if c.Budgets.MaxRuns <= 0 {
		c.Budgets.MaxRuns = d.MaxRuns
	}
	if c.Budgets.MaxSameFailure <= 0 {
		c.Budgets.MaxSameFailure = d.MaxSameFailure
	}
	if c.Budgets.DefaultTimeoutS <= 0 {
		c.Budgets.DefaultTimeoutS = d.DefaultTimeoutS
	}
	if c.Budgets.MaxTimeoutS <= 0 {
		c.Budgets.MaxTimeoutS = d.MaxTimeoutS
	}
	if c.Budgets.IdleTimeoutS <= 0 {
		c.Budgets.IdleTimeoutS = d.IdleTimeoutS
	}
	if c.Budgets.MaxOutputMB <= 0 {
		c.Budgets.MaxOutputMB = d.MaxOutputMB
	}
	return c, nil
}

// RequiresApproval reports whether c relaxes the approved baseline: a done check removed
// or changed, a budget raised, an env key, extra input or sensitive glob removed, or a
// secrets allowance or scratch glob added. Strengthening changes (added checks, inputs and sensitive
// globs, lower budgets) take effect without approval; only the baseline is protected.
func (c Charter) RequiresApproval(base Charter) bool {
	for _, b := range base.DoneChecks {
		if !slices.Contains(c.DoneChecks, b) {
			return true
		}
	}
	nb, ob := c.Budgets, base.Budgets
	if nb.MaxRuns > ob.MaxRuns || nb.MaxSameFailure > ob.MaxSameFailure || nb.DefaultTimeoutS > ob.DefaultTimeoutS ||
		nb.MaxTimeoutS > ob.MaxTimeoutS || nb.IdleTimeoutS > ob.IdleTimeoutS || nb.MaxOutputMB > ob.MaxOutputMB {
		return true
	}
	// More Builders at once, a longer Builder deadline or a slower stall check weakens
	// the crew's limits. Turning parallel off never does.
	// Turning the Reviewer off lowers the bar the owner approved.
	if base.ReviewOn() && !c.ReviewOn() {
		return true
	}
	nt, ot := c.Team, base.Team
	if c.FixAttempts() > base.FixAttempts() || c.MaxParallel() > base.MaxParallel() || nt.Builders() > ot.Builders() || nt.DeadlineMin() > ot.DeadlineMin() || nt.HeartbeatMinutes() > ot.HeartbeatMinutes() {
		return true
	}
	// A shared directory is linked from the checkout into every Builder worktree, so a
	// new one lets Builders' checks reach more of the checkout.
	if !containsAll(ot.Shared(), nt.Shared()) {
		return true
	}
	return !containsAll(c.EnvKeys, base.EnvKeys) || !containsAll(c.ExtraInputs, base.ExtraInputs) ||
		!containsAll(c.Sensitive, base.Sensitive) || !containsAll(base.SecretsAllow, c.SecretsAllow) ||
		!containsAll(base.Scratch, c.Scratch)
}

func containsAll(set, required []string) bool {
	for _, v := range required {
		if !slices.Contains(set, v) {
			return false
		}
	}
	return true
}

// Detect proposes done checks from the files in root.
func Detect(root string) []Check {
	has := func(p string) bool { _, err := os.Stat(filepath.Join(root, p)); return err == nil }
	var cs []Check
	if has("go.mod") {
		cs = append(cs, Check{Name: "go-test", Command: "go test ./..."}, Check{Name: "go-vet", Command: "go vet ./..."})
	}
	if has("pubspec.yaml") {
		if b, _ := os.ReadFile(filepath.Join(root, "pubspec.yaml")); strings.Contains(string(b), "flutter:") {
			cs = append(cs, Check{Name: "flutter-test", Command: "flutter test", TimeoutS: 1200})
		} else {
			cs = append(cs, Check{Name: "dart-test", Command: "dart test"})
		}
	}
	if has("Cargo.toml") {
		cs = append(cs, Check{Name: "cargo-test", Command: "cargo test"})
	}
	if has("package.json") {
		b, _ := os.ReadFile(filepath.Join(root, "package.json"))
		var pj struct {
			Scripts map[string]string `json:"scripts"`
		}
		_ = json.Unmarshal(b, &pj)
		if s, ok := pj.Scripts["test"]; ok && !strings.Contains(s, "no test specified") {
			cmd := "npm test"
			if strings.Contains(s, "vitest") && !strings.Contains(s, "run") {
				cmd = "npx vitest run"
			}
			cs = append(cs, Check{Name: "npm-test", Command: cmd})
		}
	}
	if has("pyproject.toml") || has("pytest.ini") || has("setup.cfg") || has("tests") && !has("go.mod") && !has("package.json") {
		if has("pyproject.toml") || has("pytest.ini") || dirHasPy(filepath.Join(root, "tests")) {
			cs = append(cs, Check{Name: "pytest", Command: "python3 -m pytest -q"})
		}
	}
	return cs
}

func dirHasPy(d string) bool {
	m, _ := filepath.Glob(filepath.Join(d, "test_*.py"))
	return len(m) > 0
}

// --- command policy ---

// Class of a command.
const (
	Allowed     = "allowed"
	Destructive = "destructive"  // needs the user's approval
	External    = "external"     // affects things outside this machine: needs approval
	LongRunning = "long_running" // never-ending: refused (tracked services come later)
)

type pat struct {
	class, why string
	re         *regexp.Regexp
}

var cmdPatterns = []pat{
	{Destructive, "recursive delete of root, home, the repo or everything", regexp.MustCompile(`\brm\s+(-\S+\s+)*-\S*[rR]\S*\s+(-\S+\s+)*("?(/|~|\$HOME|\*|\.|\.\./?)"?)(\s|$|/\*?(\s|$))`)},
	{Destructive, "discards uncommitted work (git reset --hard)", regexp.MustCompile(`\bgit\s+reset\s+.*--hard`)},
	{Destructive, "deletes untracked files (git clean -f)", regexp.MustCompile(`\bgit\s+clean\s+(-\S*\s+)*-\S*f`)},
	{Destructive, "discards changes in the whole tree", regexp.MustCompile(`\bgit\s+(checkout|restore)\s+(\S+\s+)*(--\s+)?\.(\s|$)`)},
	{Destructive, "drops stashed work", regexp.MustCompile(`\bgit\s+stash\s+(drop|clear)\b`)},
	{Destructive, "force-deletes a branch", regexp.MustCompile(`\bgit\s+branch\s+(\S+\s+)*-D\b`)},
	{Destructive, "rewrites remote history", regexp.MustCompile(`\bgit\s+push\s+.*(--force\b|--force-with-lease\b|\s-f\b|--delete\b|--mirror\b)`)},
	{Destructive, "formats or overwrites a disk", regexp.MustCompile(`\bmkfs\b|\bdd\s+.*\bof=/dev/|>\s*/dev/(sd|nvme|hd)`)},
	{Destructive, "runs as root", regexp.MustCompile(`(^|[\s;&|(])sudo\s`)},
	{Destructive, "pipes a download into a shell", regexp.MustCompile(`\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(ba|z)?sh\b`)},
	{Destructive, "drops a database or table", regexp.MustCompile(`(?i)\bDROP\s+(TABLE|DATABASE|SCHEMA)\b`)},
	{Destructive, "fork bomb / shutdown", regexp.MustCompile(`:\(\)\s*\{|\b(shutdown|reboot|poweroff)\b`)},
	{Destructive, "world-writable permissions on everything", regexp.MustCompile(`\bchmod\s+-R\s+0?777\s+/`)},
	{Destructive, "changes SHIP decisions or its Antigravity setup (user-only)", regexp.MustCompile(`(^|[\s;&|(/])ship\s+(decide|connect|install)\b`)},
	{External, "publishes to a remote", regexp.MustCompile(`\bgit\s+push\b`)},
	{External, "publishes a package or release", regexp.MustCompile(`\b(npm|yarn|pnpm|cargo|dart|flutter\s+pub|pub)\s+publish\b|\bgh\s+(release\s+create|pr\s+merge)\b|\bdocker\s+push\b`)},
	{External, "deploys or changes infrastructure", regexp.MustCompile(`\b(terraform\s+(apply|destroy)|kubectl\s+(apply|delete|rollout)|firebase\s+deploy|vercel\s+.*--prod|fly\s+deploy|gcloud\s+.*deploy)\b`)},
	{LongRunning, "starts a dev server", regexp.MustCompile(`\b(npm|yarn|pnpm|bun)\s+(run\s+)?(dev|start|serve)\b|\bflutter\s+run\b|\bpython3?\s+-m\s+http\.server\b|\bnodemon\b|\b(docker[\s-]compose)\s+up\b`)},
	{LongRunning, "runs in watch mode", regexp.MustCompile(`--watch\b|\btail\s+-[fF]\b|(^|[\s;&|])watch\s`)},
	{LongRunning, "starts an interactive program", regexp.MustCompile(`^\s*(vim?|nvim|nano|emacs|less|more|top|htop|man|ssh|python3?|node|irb|psql|mysql|sqlite3)\s*$`)},
}

// ClassifyCommand returns the class of cmd and why.
func ClassifyCommand(cmd string) (class, why string) {
	c := strings.TrimSpace(cmd)
	for _, p := range cmdPatterns {
		if p.class == LongRunning && strings.Contains(c, "--watch=false") {
			continue
		}
		if p.re.MatchString(c) {
			return p.class, p.why
		}
	}
	return Allowed, ""
}

// --- risk ---

var riskRank = map[string]int{"routine": 0, "standard": 1, "sensitive": 2}

// ValidRisk reports whether r is a risk class.
func ValidRisk(r string) bool { _, ok := riskRank[r]; return ok }

// Higher reports whether a is a higher risk than b.
func Higher(a, b string) bool { return riskRank[a] > riskRank[b] }

// SensitiveMatches returns the files matching any sensitive glob.
func SensitiveMatches(files, globs []string) []string {
	var out []string
	for _, f := range files {
		for _, g := range globs {
			if MatchGlob(g, f) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// MatchGlob matches a slash path against a glob with *, ? and **.
func MatchGlob(glob, path string) bool {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		ch := glob[i]
		switch {
		case ch == '*' && i+1 < len(glob) && glob[i+1] == '*':
			if i+2 < len(glob) && glob[i+2] == '/' {
				b.WriteString("(.*/)?")
				i += 2
			} else {
				b.WriteString(".*")
				i++
			}
		case ch == '*':
			b.WriteString("[^/]*")
		case ch == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	b.WriteString("$")
	ok, _ := regexp.MatchString(b.String(), path)
	return ok
}
