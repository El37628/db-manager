package connections

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProvisionFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadProvisionedProfilesUsesReadOnlyDefaults(t *testing.T) {
	dir := t.TempDir()
	path := writeProvisionFixture(t, dir, "profiles.json", `[
		{"name":" MySQL archive ","host":"mysql","default_database":"archive","username":"reader","password_file":"archive_secret"},
		{"name":"MariaDB","dialect":"mariadb","host":"mariadb","port":3307,"tls_mode":"verify_ca","ssl_ca_path":"ca.pem","username":"ro","password_file":"mariadb_secret"}
	]`)
	profiles, err := readProvisionedProfiles(path)
	if err != nil || len(profiles) != 2 {
		t.Fatalf("read profiles: count %d, error %v", len(profiles), err)
	}
	first := profiles[0]
	want := CreateInput{
		Name: "MySQL archive", Dialect: "mysql", Port: 3306, Host: "mysql", DefaultDatabase: "archive",
		Username: "reader", ReadOnly: true,
	}
	if first.input != want || first.passwordFile != filepath.Join(dir, "archive_secret") {
		t.Fatalf("unexpected default profile: %+v", first)
	}
	second := profiles[1].input
	if second.Dialect != "mariadb" || second.Port != 3307 || second.TLSMode != "verify_ca" ||
		second.SSLCAPath != "ca.pem" || !second.ReadOnly || second.Password != "" || second.WriteUsername != "" {
		t.Fatalf("unexpected explicit profile: %+v", second)
	}
}

func TestReadProvisionedProfilesRejectsInvalidManifestWithoutEcho(t *testing.T) {
	const privateValue = "fixture-sensitive-value"
	valid := `{"name":"Archive","password_file":"archive_secret"}`
	for _, fixture := range []struct {
		name string
		data string
	}{
		{"duplicate name", `[` + valid + `,{"name":" Archive ","password_file":"other"}]`},
		{"blank name", `[{"name":" ","password_file":"read_password"}]`},
		{"unknown key", `[{"name":"Archive","password_file":"read_password","` + privateValue + `":17}]`},
		{"case-sensitive key", `[{"name":"Archive","PASSWORD_FILE":"` + privateValue + `"}]`},
		{"duplicate key", `[{"name":"Archive","name":"Other","password_file":"read_password"}]`},
		{"write account", `[{"name":"Archive","password_file":"read_password","write_username":"` + privateValue + `"}]`},
		{"password field", `[{"name":"Archive","password":"` + privateValue + `"}]`},
		{"not an array", valid},
		{"null array", "null"},
		{"null object", "[null]"},
		{"null port", `[{"name":"Archive","password_file":"read_password","port":null}]`},
		{"missing password filename", `[{"name":"Archive"}]`},
		{"parent directory", `[{"name":"Archive","password_file":"../` + privateValue + `"}]`},
		{"subdirectory", `[{"name":"Archive","password_file":"nested/read_password"}]`},
		{"parent using backslashes", `[{"name":"Archive","password_file":"..\\` + privateValue + `"}]`},
		{"absolute filename", `[{"name":"Archive","password_file":"/` + privateValue + `"}]`},
		{"trailing token", `[` + valid + `] "` + privateValue + `"`},
		{"invalid JSON", `[` + valid + `,"` + privateValue},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			path := writeProvisionFixture(t, t.TempDir(), "profiles.json", fixture.data)
			profiles, err := readProvisionedProfiles(path)
			if err == nil || profiles != nil || strings.Contains(err.Error(), privateValue) {
				t.Fatalf("error = %v, profiles count %d", err, len(profiles))
			}
		})
	}
}

func TestReadProvisionedProfilesBoundsAndSymlinkContainment(t *testing.T) {
	dir := t.TempDir()
	var content strings.Builder
	content.WriteString("[")
	for i := range maxProvisionedProfiles + 1 {
		if i > 0 {
			content.WriteString(",")
		}
		fmt.Fprintf(&content, `{"name":"profile%d","password_file":"read_password"}`, i)
	}
	content.WriteString("]")
	path := writeProvisionFixture(t, dir, "many.json", content.String())
	if _, err := readProvisionedProfiles(path); !errors.Is(err, errProvisionTooManyProfiles) {
		t.Fatalf("too many profiles: %v", err)
	}
	path = writeProvisionFixture(t, dir, "large.json", strings.Repeat(" ", maxProvisionManifestBytes+1))
	if _, err := readProvisionedProfiles(path); !errors.Is(err, errProvisionManifestTooLarge) {
		t.Fatalf("oversized manifest: %v", err)
	}
	outside := writeProvisionFixture(t, t.TempDir(), "external", "fixture")
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	path = writeProvisionFixture(t, dir, "profiles.json", `[{"name":"Archive","password_file":"linked"}]`)
	if _, err := readProvisionedProfiles(path); !errors.Is(err, errProvisionPasswordPath) {
		t.Fatalf("escaping manifest secret symlink: %v", err)
	}
	if _, err := readProvisionedPassword(link); !errors.Is(err, errProvisionPasswordUnreadable) {
		t.Fatalf("escaping password symlink: %v", err)
	}
}

func TestReadProvisionedPasswordStripsOnlyOneNewline(t *testing.T) {
	dir := t.TempDir()
	for _, fixture := range []struct{ input, want string }{
		{"  fixture  \r\n", "  fixture  "},
		{"fixture\n\n", "fixture\n"},
		{"fixture\r", "fixture\r"},
		{"  ", "  "},
	} {
		path := writeProvisionFixture(t, dir, "fixture", fixture.input)
		password, err := readProvisionedPassword(path)
		if err != nil || password != fixture.want {
			t.Fatalf("newline normalization did not preserve the expected bytes: %v", err)
		}
	}
	for _, data := range []string{"", "\n", "\r\n"} {
		path := writeProvisionFixture(t, dir, "empty", data)
		if _, err := readProvisionedPassword(path); !errors.Is(err, errProvisionPasswordEmpty) {
			t.Fatalf("empty password: %v", err)
		}
	}
	path := writeProvisionFixture(t, dir, "large", strings.Repeat("x", maxProvisionPasswordBytes+1))
	if _, err := readProvisionedPassword(path); !errors.Is(err, errProvisionPasswordTooLarge) {
		t.Fatalf("oversized password: %v", err)
	}
	if _, err := readProvisionedPassword(dir); !errors.Is(err, errProvisionPasswordUnreadable) {
		t.Fatalf("directory as password: %v", err)
	}
}
