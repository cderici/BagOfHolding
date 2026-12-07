// Package deploy holds the deployment files: the compose files, the
// Traefik example and the operator guide. Its tests check them against
// the code, since a typo there would only show up on a real host, and run
// the guide's SQL against Postgres.
package deploy

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// lines returns the trimmed lines of text as a set.
func lines(text string) map[string]bool {
	set := map[string]bool{}
	for l := range strings.Lines(text) {
		set[strings.TrimSpace(l)] = true
	}
	return set
}

// settings returns the DEPOT_ variables internal/config reads.
func settings(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, m := range regexp.MustCompile(`\bget(?:env)?\("(DEPOT_[A-Z0-9_]+)"`).FindAllStringSubmatch(read(t, "../internal/config/config.go"), -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	slices.Sort(names)
	want := []string{"DEPOT_DATABASE_URL_FILE", "DEPOT_LISTEN", "DEPOT_MAX_PHOTO_BYTES", "DEPOT_PUBLIC_URL", "DEPOT_TITLE", "DEPOT_TRUSTED_PROXIES"}
	if !slices.Equal(names, want) {
		t.Fatalf("config.go reads %v; update this test and the deployment files for %v", names, want)
	}
	return names
}

// composeFiles are the compose file and its two certificate overrides.
var composeFiles = []string{"compose.yaml", "compose.tls.yaml", "compose.client-cert.yaml"}

// TestSettingNamesExist checks that every DEPOT_ variable the deployment
// files mention is one the configuration reads, or one that only compose
// and the end-to-end runner define.
func TestSettingNamesExist(t *testing.T) {
	known := settings(t)
	composeOnly := []string{"DEPOT_IMAGE", "DEPOT_BIND", "DEPOT_PORT", "DEPOT_E2E_PORT"}
	files := append(slices.Clone(composeFiles), "traefik/depot.yml", "README.md", "../e2e/compose.e2e.yaml", "../e2e/run.sh")
	for _, file := range files {
		for _, name := range regexp.MustCompile(`DEPOT_[A-Z0-9_]+`).FindAllString(read(t, file), -1) {
			if !slices.Contains(known, name) && !slices.Contains(composeOnly, name) {
				t.Errorf("%s mentions %s, which the configuration doesn't read", file, name)
			}
		}
	}
}

// TestComposeEnvironment checks that compose passes every setting the
// configuration reads: each from the variable of the same name, except the
// listen address and the URL file, which the container fixes.
func TestComposeEnvironment(t *testing.T) {
	compose := read(t, "compose.yaml")
	passed := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s+(DEPOT_[A-Z0-9_]+): (.*)$`).FindAllStringSubmatch(compose, -1) {
		passed[m[1]] = m[2]
	}
	fixed := map[string]string{
		"DEPOT_LISTEN":            `":8080"`,
		"DEPOT_DATABASE_URL_FILE": "/run/secrets/depot_db",
	}
	for _, name := range settings(t) {
		value, ok := passed[name]
		switch {
		case !ok:
			t.Errorf("compose.yaml does not pass %s", name)
		case fixed[name] != "":
			if value != fixed[name] {
				t.Errorf("compose.yaml sets %s to %s, want %s", name, value, fixed[name])
			}
		case !strings.HasPrefix(value, "${"+name+":") && value != "${"+name+"}":
			t.Errorf("compose.yaml sets %s from %s, not from ${%s}", name, value, name)
		}
	}
	if len(passed) != len(settings(t)) {
		t.Errorf("compose.yaml passes %d DEPOT_ settings, want %d", len(passed), len(settings(t)))
	}
}

// imageRef matches an image reference such as name:tag or
// registry/name:tag@sha256:digest.
var imageRef = regexp.MustCompile(`\b([a-z][a-z0-9.-]*(?:/[a-z0-9._-]+)*):([A-Za-z0-9][A-Za-z0-9._-]*)(@sha256:[0-9a-f]{64})?`)

// TestImagesArePinned checks that every image the build, the tests and the
// end-to-end runner use is pinned to a tag and a digest, and that the
// end-to-end Postgres is the one "make test" uses. Depot's own image is
// built, not pulled, so compose.yaml names it without a digest.
func TestImagesArePinned(t *testing.T) {
	refs := map[string][]string{}
	for _, m := range regexp.MustCompile(`(?m)^FROM (\S+)`).FindAllStringSubmatch(read(t, "../Dockerfile"), -1) {
		refs["Dockerfile"] = append(refs["Dockerfile"], m[1])
	}
	for _, file := range []string{"../scripts/with-postgres.sh", "../e2e/compose.e2e.yaml", "../e2e/run.sh"} {
		// Shell scripts name their images in the variables image, busybox
		// and playwright; compose files in image: lines.
		for _, m := range regexp.MustCompile(`(?m)^(?:(?:image|busybox|playwright)=|\s+image: )(\S+)$`).FindAllStringSubmatch(read(t, file), -1) {
			refs[file] = append(refs[file], m[1])
		}
	}
	want := map[string]int{"Dockerfile": 2, "../scripts/with-postgres.sh": 1, "../e2e/compose.e2e.yaml": 1, "../e2e/run.sh": 2}
	for file, n := range want {
		if len(refs[file]) != n {
			t.Errorf("%s has %d image references %v, want %d", file, len(refs[file]), refs[file], n)
		}
	}
	for file, rs := range refs {
		for _, r := range rs {
			if m := imageRef.FindStringSubmatch(r); m == nil || m[0] != r || m[3] == "" || m[2] == "latest" {
				t.Errorf("%s: image %s is not pinned to a tag and a digest", file, r)
			}
		}
	}
	if pg, e2e := refs["../scripts/with-postgres.sh"], refs["../e2e/compose.e2e.yaml"]; len(pg) == 1 && len(e2e) == 1 && pg[0] != e2e[0] {
		t.Errorf("the end-to-end Postgres %s differs from the one make test uses, %s", e2e[0], pg[0])
	}
	for _, file := range composeFiles {
		if strings.Contains(read(t, file), ":latest") {
			t.Errorf("%s uses a :latest image", file)
		}
	}
}

// TestComposeMatchesTheImage checks the container contract: the port, the
// user, the command, the read-only root and the published address.
func TestComposeMatchesTheImage(t *testing.T) {
	c := lines(read(t, "compose.yaml"))
	for _, want := range []string{
		"name: depot",
		`DEPOT_LISTEN: ":8080"`,
		`- "${DEPOT_BIND:?set DEPOT_BIND to the address the proxy reaches}:${DEPOT_PORT:-8080}:8080"`,
		"DEPOT_DATABASE_URL_FILE: /run/secrets/depot_db",
		"read_only: true",
		"cap_drop: [ALL]",
		// Named, because the size options don't work with every daemon's
		// default driver (journald refuses them).
		"driver: json-file",
		`security_opt: ["no-new-privileges:true"]`,
	} {
		if !c[want] {
			t.Errorf("compose.yaml lacks the line %q", want)
		}
	}
	d := lines(read(t, "../Dockerfile"))
	for _, want := range []string{"ENV CGO_ENABLED=0", "EXPOSE 8080", "USER 65532:65532", `ENTRYPOINT ["/depot"]`, `CMD ["serve"]`} {
		if !d[want] {
			t.Errorf("Dockerfile lacks the line %q", want)
		}
	}
	if strings.Contains(read(t, "../Dockerfile"), "VOLUME") {
		t.Error("the Dockerfile declares a volume; all state is in Postgres")
	}
	if strings.Contains(read(t, "compose.yaml"), "volumes:") {
		t.Error("compose.yaml mounts a volume; all state is in Postgres")
	}
}

// TestSecretFileOwner checks that the guide and the end-to-end runner give
// the URL file the image's user and mode 400, so Depot can read it and no
// one else can.
func TestSecretFileOwner(t *testing.T) {
	user := regexp.MustCompile(`(?m)^USER (\S+)$`).FindStringSubmatch(read(t, "../Dockerfile"))
	if user == nil {
		t.Fatal("the Dockerfile has no USER line")
	}
	guide := read(t, "README.md")
	for _, want := range []string{"sudo chown " + user[1] + " depot_db", "sudo chmod 400 depot_db"} {
		if !lines(guide)[want] {
			t.Errorf("README.md lacks the line %q", want)
		}
	}
	for _, m := range regexp.MustCompile(`chown (\S+)`).FindAllStringSubmatch(guide, -1) {
		if m[1] != user[1] {
			t.Errorf("README.md gives a file to %s, not to the image's user %s", m[1], user[1])
		}
	}
	for _, m := range regexp.MustCompile(`chmod (\S+)`).FindAllStringSubmatch(guide, -1) {
		if m[1] != "400" {
			t.Errorf("README.md sets mode %s, want 400", m[1])
		}
	}
	if want := "chown " + user[1] + " /w/depot_db && chmod 400 /w/depot_db"; !strings.Contains(read(t, "../e2e/run.sh"), want) {
		t.Errorf("e2e/run.sh doesn't set up the URL file with %q", want)
	}
}

// TestStopGracePeriod checks that compose waits longer for Depot to stop
// than Depot waits for requests in progress, so Docker doesn't kill it
// in the middle.
func TestStopGracePeriod(t *testing.T) {
	m := regexp.MustCompile(`(?m)^\s+stop_grace_period: (\S+)$`).FindStringSubmatch(read(t, "compose.yaml"))
	if m == nil {
		t.Fatal("compose.yaml has no stop_grace_period")
	}
	grace, err := time.ParseDuration(m[1])
	if err != nil {
		t.Fatal(err)
	}
	s := regexp.MustCompile(`shutdownTimeout\s*=\s*(\d+) \* time\.Second`).FindStringSubmatch(read(t, "../cmd/depot/serve.go"))
	if s == nil {
		t.Fatal("serve.go has no shutdownTimeout in seconds")
	}
	n, _ := strconv.Atoi(s[1])
	if wait := time.Duration(n) * time.Second; grace <= wait {
		t.Errorf("stop_grace_period %v is not longer than the shutdown wait %v", grace, wait)
	}
}

// secrets returns the secrets a compose file declares, each with its file,
// and the ones its depot service mounts.
func secrets(t *testing.T, file string) (declared map[string]string, mounted []string) {
	t.Helper()
	text := read(t, file)
	declared = map[string]string{}
	top := regexp.MustCompile(`(?ms)^secrets:\n((?:  .*\n?)*)`).FindStringSubmatch(text)
	if top != nil {
		for _, m := range regexp.MustCompile(`(?m)^  ([a-z_]+):\n    file: (\S+)$`).FindAllStringSubmatch(top[1], -1) {
			declared[m[1]] = m[2]
		}
	}
	svc := regexp.MustCompile(`(?m)^    secrets:\n((?:      - .*\n?)*)`).FindStringSubmatch(text)
	if svc != nil {
		for _, m := range regexp.MustCompile(`- ([a-z_]+)`).FindAllStringSubmatch(svc[1], -1) {
			mounted = append(mounted, m[1])
		}
	}
	return declared, mounted
}

// TestSecrets checks the secrets of the compose files: each is mounted by
// the service, comes from the file of its own name next to the compose
// file, and every /run/secrets path in the guide is one of them.
func TestSecrets(t *testing.T) {
	want := map[string][]string{
		"compose.yaml":             {"depot_db"},
		"compose.tls.yaml":         {"depot_db_ca"},
		"compose.client-cert.yaml": {"depot_db_cert", "depot_db_key"},
	}
	all := map[string]bool{}
	for _, file := range composeFiles {
		declared, mounted := secrets(t, file)
		var names []string
		for name, from := range declared {
			names = append(names, name)
			all[name] = true
			if from != "./"+name {
				t.Errorf("%s: secret %s comes from %s, want ./%s", file, name, from, name)
			}
		}
		slices.Sort(names)
		slices.Sort(mounted)
		if !slices.Equal(names, want[file]) || !slices.Equal(mounted, want[file]) {
			t.Errorf("%s declares %v and mounts %v, want %v", file, names, mounted, want[file])
		}
	}
	for _, m := range regexp.MustCompile(`/run/secrets/([a-z_]+)`).FindAllStringSubmatch(read(t, "README.md"), -1) {
		if !all[m[1]] {
			t.Errorf("README.md names /run/secrets/%s, which no compose file mounts", m[1])
		}
	}
}

// TestGuideCommands checks that every depot command in the guide is one
// the usage text lists.
func TestGuideCommands(t *testing.T) {
	usage := regexp.MustCompile("(?s)const usage = `(.*?)`").FindStringSubmatch(read(t, "../cmd/depot/main.go"))
	if usage == nil {
		t.Fatal("main.go has no usage text")
	}
	// commands holds each command, and each command followed by one of
	// its flags ("admin import --dry-run").
	commands := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+(?: [a-z]+)*)( .*)?$`).FindAllStringSubmatch(usage[1], -1) {
		commands[m[1]] = true
		for _, flag := range regexp.MustCompile(`--[a-z-]+`).FindAllString(m[2], -1) {
			commands[m[1]+" "+flag] = true
		}
	}
	if !commands["serve"] || !commands["admin enroll"] || !commands["admin import"] {
		t.Fatalf("read the commands %v from the usage text", commands)
	}
	found := 0
	for _, m := range regexp.MustCompile(`(?m)/depot((?: [a-z]+)+)(.*)$`).FindAllStringSubmatch(read(t, "README.md"), -1) {
		found++
		cmd := strings.TrimSpace(m[1])
		if !commands[cmd] {
			t.Errorf("README.md runs depot %q, which the usage text doesn't list", cmd)
			continue
		}
		for _, flag := range regexp.MustCompile(`--[a-z-]+`).FindAllString(m[2], -1) {
			if !commands[cmd+" "+flag] {
				t.Errorf("README.md runs depot %s with %s, which the usage text doesn't give it", cmd, flag)
			}
		}
	}
	if found < 3 {
		t.Errorf("README.md runs only %d depot commands", found)
	}
}

// TestGuideComposeCommands checks the guide's compose usage: a command
// that reads standard input runs with -T (without it, compose waits for a
// terminal), and every compose file the guide names exists.
func TestGuideComposeCommands(t *testing.T) {
	guide := read(t, "README.md")
	for l := range strings.Lines(guide) {
		if strings.Contains(l, "docker compose exec") && strings.Contains(l, " < ") && !strings.Contains(l, "docker compose exec -T ") {
			t.Errorf("README.md reads standard input without -T: %s", strings.TrimSpace(l))
		}
	}
	names := regexp.MustCompile(`compose[a-z.-]*\.yaml`).FindAllString(guide, -1)
	if len(names) < 3 {
		t.Fatalf("README.md names only the compose files %v", names)
	}
	for _, name := range names {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("README.md names %s: %v", name, err)
		}
	}
}

// TestSecretFilesAreIgnored checks that git and the Docker build context
// leave out the files that hold the database URL and keys, and database
// dumps.
func TestSecretFilesAreIgnored(t *testing.T) {
	// A .gitignore pattern without a slash matches in every folder; a
	// .dockerignore pattern only at the top, unless it starts with **/.
	dump := map[string]string{"../.gitignore": "*.dump", "../.dockerignore": "**/*.dump"}
	for file, env := range map[string]string{"../.gitignore": ".env", "../.dockerignore": "**/.env"} {
		l := lines(read(t, file))
		for _, want := range []string{"deploy/depot_db*", "e2e/depot_db", env, dump[file]} {
			if !l[want] {
				t.Errorf("%s lacks the line %q", file, want)
			}
		}
	}
}
