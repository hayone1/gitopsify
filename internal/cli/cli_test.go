package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/hayone1/gitopsify/pkg/config"
)

const fixture = "../../testdata/clusters/clickops.yaml"

// run executes the command line and returns its exit code, stdout and
// stderr.
func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	outc, errc := make(chan string), make(chan string)
	go func() { b, _ := io.ReadAll(ro); outc <- string(b) }()
	go func() { b, _ := io.ReadAll(re); errc <- string(b) }()

	o := &options{}
	root := newRoot(o)
	root.SetArgs(append([]string{"--no-input", "--no-color"}, args...))
	code := 0
	if err := root.ExecuteContext(context.Background()); err != nil {
		code = 1
		if ee, ok := err.(*exitError); ok {
			code = ee.code
			if ee.msg != "" {
				o.ui().Errorf("%s", ee.msg)
			}
		} else {
			o.ui().Errorf("%v", err)
		}
	}
	wo.Close()
	we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return code, <-outc, <-errc
}

func chdir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	return abs
}

func TestHelpGroupsFlags(t *testing.T) {
	code, out, _ := run(t, "generate", "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, section := range []string{"\nScope:\n", "\nHelm:\n", "\nSecrets:\n", "\nOutput:\n", "\nGit:\n", "\nTarget cluster access:\n", "\nSource cluster access:\n", "\nGlobal Flags:\n"} {
		if !strings.Contains(out, section) {
			t.Errorf("missing section %q", strings.TrimSpace(section))
		}
	}
	if strings.Contains(out, "--from-file kubectl") {
		t.Error("backquotes in a usage string turned into a value name")
	}
}

func TestScanJSON(t *testing.T) {
	dump := chdir(t)
	code, out, errOut := run(t, "scan", "--from-file", dump, "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var r scanReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(r.Apps) == 0 || r.ExcludedByRule["system-namespaces"] == 0 {
		t.Errorf("unexpected report: %d apps, %v", len(r.Apps), r.ExcludedByRule)
	}
}

func TestGenerateAndRegenerate(t *testing.T) {
	dump := chdir(t)
	args := []string{"generate", "--from-file", dump, "--tool", "flux", "--env", "uat", "--repo-url", "https://example.com/gitops.git", "-o", "out"}
	code, out, errOut := run(t, args...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	// There is no ./gitopsify.yaml, so the next steps name the written one.
	if want := "gitopsify bootstrap -c out/gitopsify.yaml --env uat"; !strings.Contains(out+errOut, want) {
		t.Errorf("next steps don't contain %q:\n%s%s", want, out, errOut)
	}
	for _, f := range []string{"out/gitopsify.yaml", "out/MIGRATION_REPORT.md", "out/clusters/uat/flux-system/gotk-sync.yaml"} {
		if _, err := os.Stat(f); err != nil {
			t.Error(err)
		}
	}
	// A file added by hand survives regeneration; the written configuration
	// regenerates the same tree.
	if err := os.WriteFile("out/NOTES.md", []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, "generate", "--from-file", dump, "-c", "out/gitopsify.yaml"); code != 0 {
		t.Fatalf("regenerate: exit %d: %s", code, errOut)
	}
	if _, err := os.Stat("out/NOTES.md"); err != nil {
		t.Error("hand-written file removed")
	}
	cfg, err := config.Load("out/gitopsify.yaml")
	if err != nil || cfg.Output.Tool != config.ToolFlux || cfg.Environments[0].Name != "uat" {
		t.Errorf("written configuration: %+v, %v", cfg, err)
	}
	// The next steps name the configuration that describes the output: the
	// written one when flags changed the file, otherwise the file.
	if code, out, errOut := run(t, "generate", "--from-file", dump, "-c", "out/gitopsify.yaml", "-o", "out 2"); code != 0 || !strings.Contains(out+errOut, "bootstrap -c 'out 2/gitopsify.yaml' --env uat") {
		t.Errorf("next steps with -c and -o: exit %d: %s%s", code, out, errOut)
	}
	data, err := os.ReadFile("out/gitopsify.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("gitopsify.yaml", data, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, "generate", "--from-file", dump); code != 0 || !strings.Contains(out+errOut, "bootstrap --env uat") {
		t.Errorf("next steps with ./gitopsify.yaml: exit %d: %s%s", code, out, errOut)
	}
	if code, out, errOut := run(t, "generate", "--from-file", dump, "--tool", "argocd"); code != 0 || !strings.Contains(out+errOut, "bootstrap -c gitops/gitopsify.yaml --env uat") {
		t.Errorf("next steps with ./gitopsify.yaml and --tool: exit %d: %s%s", code, out, errOut)
	}
	// The commands that read the source again get the same dump.
	if _, out, errOut := run(t, "generate", "--from-file", dump, "-o", "out"); !strings.Contains(out+errOut, "--env uat --from-file "+dump+" && gitopsify diff") {
		t.Errorf("next steps without --from-file: %s%s", out, errOut)
	}
	// Connection flags are asked for again, also when a file is used as it is.
	const hint = "connection settings of this run"
	for _, args := range [][]string{{}, {"-c", "out/gitopsify.yaml"}, {"-c", "out/gitopsify.yaml", "-o", "out3"}} {
		args = append([]string{"generate", "--from-file", dump}, args...)
		if code, out, errOut := run(t, args...); code != 0 || strings.Contains(out+errOut, hint) {
			t.Errorf("%v: exit %d: %s%s", args, code, out, errOut)
		}
		args = append(args, "--target-kubeconfig", "kc")
		if code, out, errOut := run(t, args...); code != 0 || !strings.Contains(out+errOut, hint) {
			t.Errorf("%v: exit %d: %s%s", args, code, out, errOut)
		}
	}
	t.Setenv("T", "secret")
	for _, c := range []struct {
		run, saved config.Access
		same       bool
	}{
		{config.Access{Context: "uat"}, config.Access{Context: "uat"}, true},
		{config.Access{Context: "other"}, config.Access{Context: "uat"}, false},
		{config.Access{Token: "secret"}, config.Access{TokenFile: "token"}, true},
		{config.Access{Token: "flag"}, config.Access{}, false},
		{config.Access{}, config.Access{ImpersonateGroups: []string{}}, true},
	} {
		if got := sameAccess(c.run, c.saved, "T"); got != c.same {
			t.Errorf("sameAccess(%+v, %+v) = %v", c.run, c.saved, got)
		}
	}
	// Another directory not made by gitopsify is refused without --force.
	if err := os.MkdirAll("other", 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile("other/x", nil, 0o644)
	if code, _, errOut := run(t, "generate", "--from-file", dump, "-o", "other"); code == 0 || !strings.Contains(errOut, "--force") {
		t.Errorf("expected a refusal, got %d: %s", code, errOut)
	}
}

func TestDryRunAndDuplicateEnv(t *testing.T) {
	dump := chdir(t)
	code, out, _ := run(t, "generate", "--from-file", dump, "--dry-run", "-o", "x")
	if code != 0 || !strings.Contains(out, "x/MIGRATION_REPORT.md") {
		t.Errorf("dry run: %d\n%s", code, out)
	}
	if _, err := os.Stat("x"); err == nil {
		t.Error("dry run wrote files")
	}
	if code, _, errOut := run(t, "generate", "--from-file", dump, "--env", "uat", "--env", "uat"); code == 0 || !strings.Contains(errOut, "given twice") {
		t.Errorf("duplicate --env: %d %s", code, errOut)
	}
}

func TestValidationErrors(t *testing.T) {
	dump := chdir(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"generate", "--from-file", dump, "--tool", "argocd"}, "output.repo.url"},
		{[]string{"generate", "--from-file", dump, "--secrets", "plain"}, "allowPlain"},
		{[]string{"scan", "--from-file", dump, "--disable-rule", "nope"}, "unknown rule"},
		{[]string{"scan", "--from-file", dump, "--server", "10.0.0.1:6443"}, "must be a URL"},
		{[]string{"scan", "--from-file", dump, "--wave", "x"}, "expected key=value"},
		{[]string{"generate", "--from-file", dump, "--env", "a", "--env", "b", "--target-context", "x"}, "exactly one environment"},
		{[]string{"check", "--from-file", dump, "--env", "uat"}, "no cluster to connect to"},
	} {
		code, _, errOut := run(t, c.args...)
		if code == 0 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, want %q in:\n%s", c.args, code, c.want, errOut)
		}
	}
}

func TestTargetFlagsAndTokens(t *testing.T) {
	o := &options{}
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	o.addGlobal(cmd.Flags())
	o.addOutput(cmd.Flags())
	o.addTarget(cmd.Flags())
	t.Setenv(envSourceToken, "from-env")
	t.Setenv(envTargetToken, "target-env")
	t.Chdir(t.TempDir())
	if err := cmd.Flags().Parse([]string{"--env", "uat=uat-ctx", "--target-kubeconfig", "~/uat.yaml", "--target-as", "jane"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := o.load(cmd)
	if err != nil {
		t.Fatal(err)
	}
	src, env := cfg.Source.Access, cfg.Environments[0].Cluster.Access
	if src.Token != "from-env" {
		t.Errorf("source token %q", src.Token)
	}
	if env.Context != "uat-ctx" || env.Kubeconfig != "~/uat.yaml" || env.Impersonate != "jane" || env.Token != "target-env" {
		t.Errorf("target access %+v", env)
	}
	b, _ := cfg.Marshal()
	if bytes.Contains(b, []byte("from-env")) || bytes.Contains(b, []byte("target-env")) {
		t.Error("a token reached the written configuration")
	}
}

func TestDoctorOffline(t *testing.T) {
	dump := chdir(t)
	code, out, errOut := run(t, "doctor", "--from-file", dump)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "from-file") || !strings.Contains(out, "no cluster configured") {
		t.Errorf("doctor output:\n%s", out)
	}
	code, out, _ = run(t, "doctor", "--from-file", dump, "--tool", "flux", "--format", "json")
	var findings []finding
	if err := json.Unmarshal([]byte(out), &findings); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if code != 1 {
		t.Errorf("a missing --repo-url for flux must fail, got %d", code)
	}
}

func TestSkillsInstall(t *testing.T) {
	dir := t.TempDir()
	if code, _, errOut := run(t, "skills", "install", "--dir", dir); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "gitopsify-migrate", "references", "report-warnings.md")); err != nil {
		t.Error(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if code, _, errOut := run(t, "skills", "install", "--agent", "codex,claude"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, d := range []string{".agents/skills/gitopsify-migrate/SKILL.md", ".claude/skills/gitopsify-git-remote/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(home, d)); err != nil {
			t.Error(err)
		}
	}
	if code, _, _ := run(t, "skills", "install", "--agent", "vim"); code == 0 {
		t.Error("unknown agent accepted")
	}
}

func TestVersionAndRules(t *testing.T) {
	if code, out, _ := run(t, "version"); code != 0 || !strings.HasPrefix(out, "gitopsify ") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, out, _ := run(t, "rules"); code != 0 || !strings.Contains(out, "platform-crds") || !strings.Contains(out, "terminating") {
		t.Errorf("rules: %d\n%s", code, out)
	}
}

// TestCommandReferenceIsCurrent keeps docs/commands.md in step with the
// commands; run `make docs` after changing a command or flag.
func TestCommandReferenceIsCurrent(t *testing.T) {
	want := commandReference(newRoot(&options{}))
	got, err := os.ReadFile("../../docs/commands.md")
	if err != nil || string(got) != want {
		if os.Getenv("UPDATE_DOCS") != "" {
			if err := os.WriteFile("../../docs/commands.md", []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		t.Error("docs/commands.md is out of date: run make docs")
	}
}

// TestInitWritesResources: init writes a Migration resource in the syntax
// of the file it's asked for, and generate reads each back.
func TestInitWritesResources(t *testing.T) {
	dump := chdir(t)
	for file, start := range map[string]string{
		"gitopsify.yaml": config.SchemaHeader,
		"gitopsify.json": "{\n  \"apiVersion\": \"gitopsify.io/v1alpha1\",\n  \"kind\": \"Migration\",\n  \"metadata\": {\n    \"name\": \"kind-test\"",
		"gitopsify.hcl":  "# gitopsify migration.",
	} {
		t.Run(file, func(t *testing.T) {
			if code, _, errOut := run(t, "init", "--context", "kind-test", "--tool", "flux", "--env", "uat=uat", "--repo-url", "https://example.com/gitops.git", "-f", file); code != 0 {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(b), start) || !strings.Contains(string(b), "spec") {
				t.Fatalf("%s:\n%s", file, b)
			}
			cfg, err := config.Load(file)
			if err != nil || cfg.Metadata.Name != "kind-test" || cfg.Source.Context != "kind-test" || cfg.Output.Tool != config.ToolFlux {
				t.Fatalf("%+v %v", cfg, err)
			}
			out := "out-" + strings.TrimPrefix(filepath.Ext(file), ".")
			if code, _, errOut := run(t, "generate", "--from-file", dump, "-c", file, "-o", out); code != 0 {
				t.Fatalf("generate: exit %d: %s", code, errOut)
			}
			copy, err := config.Load(filepath.Join(out, "gitopsify.yaml"))
			if err != nil || copy.Metadata.Name != "kind-test" {
				t.Errorf("generated copy: %+v %v", copy, err)
			}
		})
	}
}

// TestRegenerateExitCodeAndMerge: --exit-code tells a scheduled job whether
// the repository changed; hand edits and files of one's own follow the
// merge settings.
func TestRegenerateExitCodeAndMerge(t *testing.T) {
	dump := chdir(t)
	gen := func(extra ...string) (int, string, string) {
		return run(t, append([]string{"generate", "--from-file", dump, "-o", "out", "--exit-code"}, extra...)...)
	}
	if code, _, errOut := gen(); code != 2 {
		t.Fatalf("first run: %d %s", code, errOut)
	}
	if code, out, errOut := gen(); code != 0 || !strings.Contains(errOut+out, "0 changed") {
		t.Fatalf("unchanged rerun: %d %s %s", code, out, errOut)
	}
	// Dry run: the plan, and 2 when something would change.
	report := "out/MIGRATION_REPORT.md"
	if err := os.WriteFile(report, []byte("my notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := gen("--dry-run", "--edited", "fail")
	if code != 1 || !strings.Contains(errOut, "changed by hand") || !strings.Contains(errOut, "MIGRATION_REPORT.md") {
		t.Errorf("--edited fail: %d %s %s", code, out, errOut)
	}
	// (--keep is recorded in the written gitopsify.yaml: that changes.)
	code, out, _ = gen("--dry-run", "--keep", "MIGRATION_REPORT.md")
	if code != 2 || !strings.Contains(out, "= out/MIGRATION_REPORT.md") || !strings.Contains(out, "~ out/gitopsify.yaml") {
		t.Errorf("--keep dry run: %d %s", code, out)
	}
	code, out, errOut = gen("--dry-run")
	if code != 2 || !strings.Contains(out, "~ out/MIGRATION_REPORT.md") || !strings.Contains(errOut, "would overwrite") {
		t.Errorf("dry run of an overwrite: %d %s %s", code, out, errOut)
	}
	if b, _ := os.ReadFile(report); string(b) != "my notes" {
		t.Error("the dry run wrote")
	}
	if code, _, errOut := gen(); code != 2 || !strings.Contains(errOut, "changed by hand") {
		t.Errorf("overwriting an edit: %d %s", code, errOut)
	}
	// A file of one's own where gitopsify writes stops the run.
	if err := os.Remove("out/README.md"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile("out/.gitopsify/generated.txt")
	_ = os.WriteFile("out/.gitopsify/generated.txt", []byte(strings.Replace(string(b), "README.md\n", "", 1)), 0o644)
	_ = os.WriteFile("out/README.md", []byte("my readme"), 0o644)
	if code, _, errOut := gen(); code != 1 || !strings.Contains(errOut, "didn't write") {
		t.Errorf("unmanaged file: %d %s", code, errOut)
	}
	if code, _, errOut := gen("--unmanaged", "keep"); code == 1 {
		t.Errorf("--unmanaged keep: %s", errOut)
	}
	if b, _ := os.ReadFile("out/README.md"); string(b) != "my readme" {
		t.Error("kept file overwritten")
	}
	if code, _, errOut := gen("--push-branch", "x"); code != 1 || !strings.Contains(errOut, "--push") {
		t.Errorf("--push-branch without --push: %d %s", code, errOut)
	}
}
