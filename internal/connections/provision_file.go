package connections

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/storage"
)

const (
	maxProvisionedProfiles    = 64
	maxProvisionManifestBytes = 256 << 10
	maxProvisionPasswordBytes = 4 << 10
)

var (
	errProvisionManifestUnreadable = errors.New("connection manifest must be a readable regular file")
	errProvisionManifestTooLarge   = errors.New("connection manifest exceeds the 256 KiB limit")
	errProvisionManifestInvalid    = errors.New("connection manifest must contain a JSON array of valid connection objects")
	errProvisionTooManyProfiles    = errors.New("connection manifest exceeds the 64 profile limit")
	errProvisionProfileNames       = errors.New("connection manifest requires distinct, nonempty profile names")
	errProvisionPasswordPath       = errors.New("each connection profile requires a password filename in the manifest directory")
	errProvisionPasswordUnreadable = errors.New("connection password file must be a readable regular file in the manifest directory")
	errProvisionPasswordTooLarge   = errors.New("connection password file exceeds the 4 KiB limit")
	errProvisionPasswordEmpty      = errors.New("connection password file is empty")
)

type provisionedProfile struct {
	input        CreateInput
	passwordFile string
}

func readProvisionedProfiles(path string) ([]provisionedProfile, error) {
	raw, err := readProvisionFile(path, maxProvisionManifestBytes, errProvisionManifestUnreadable, errProvisionManifestTooLarge)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, errProvisionManifestInvalid
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	if !consumeProvisionDelimiter(decoder, '[') {
		return nil, errProvisionManifestInvalid
	}
	profiles := make([]provisionedProfile, 0)
	names := make(map[string]struct{})
	for decoder.More() {
		if len(profiles) == maxProvisionedProfiles {
			return nil, errProvisionTooManyProfiles
		}
		profile, err := decodeProvisionedProfile(decoder)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(profile.input.Name)
		if _, found := names[name]; name == "" || found {
			return nil, errProvisionProfileNames
		}
		names[name] = struct{}{}
		profile.input.Name = name
		if !isProvisionPasswordFilename(profile.passwordFile) {
			return nil, errProvisionPasswordPath
		}
		file, err := storage.ResolveUnderDir(filepath.Dir(path), profile.passwordFile)
		if err != nil {
			return nil, errProvisionPasswordPath
		}
		profile.passwordFile = file
		profiles = append(profiles, profile)
	}
	if !consumeProvisionDelimiter(decoder, ']') {
		return nil, errProvisionManifestInvalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errProvisionManifestInvalid
	}
	return profiles, nil
}

func decodeProvisionedProfile(decoder *json.Decoder) (provisionedProfile, error) {
	if !consumeProvisionDelimiter(decoder, '{') {
		return provisionedProfile{}, errProvisionManifestInvalid
	}
	profile := provisionedProfile{input: CreateInput{ReadOnly: true}}
	seen := make(map[string]struct{})
	for decoder.More() {
		token, err := decoder.Token()
		field, ok := token.(string)
		if err != nil || !ok {
			return provisionedProfile{}, errProvisionManifestInvalid
		}
		if _, duplicate := seen[field]; duplicate {
			return provisionedProfile{}, errProvisionManifestInvalid
		}
		seen[field] = struct{}{}

		if field == "port" {
			var port *int
			if err := decoder.Decode(&port); err != nil || port == nil {
				return provisionedProfile{}, errProvisionManifestInvalid
			}
			profile.input.Port = *port
			continue
		}

		var dest *string
		switch field {
		case "name":
			dest = &profile.input.Name
		case "dialect":
			dest = &profile.input.Dialect
		case "host":
			dest = &profile.input.Host
		case "default_database":
			dest = &profile.input.DefaultDatabase
		case "tls_mode":
			dest = &profile.input.TLSMode
		case "ssl_ca_path":
			dest = &profile.input.SSLCAPath
		case "username":
			dest = &profile.input.Username
		case "password_file":
			dest = &profile.passwordFile
		default:
			return provisionedProfile{}, errProvisionManifestInvalid
		}
		var value *string
		if err := decoder.Decode(&value); err != nil || value == nil {
			return provisionedProfile{}, errProvisionManifestInvalid
		}
		*dest = *value
	}
	if !consumeProvisionDelimiter(decoder, '}') {
		return provisionedProfile{}, errProvisionManifestInvalid
	}
	if strings.TrimSpace(profile.input.Dialect) == "" {
		profile.input.Dialect = "mysql"
	}
	if profile.input.Port == 0 {
		profile.input.Port = 3306
	}
	return profile, nil
}

func consumeProvisionDelimiter(decoder *json.Decoder, want json.Delim) bool {
	token, err := decoder.Token()
	return err == nil && token == want
}

func isProvisionPasswordFilename(name string) bool {
	return strings.TrimSpace(name) != "" && filepath.IsLocal(name) && name == filepath.Base(name) &&
		!strings.ContainsAny(name, `\:/`) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func readProvisionedPassword(filePath string) (string, error) {
	raw, err := readProvisionFile(filePath, maxProvisionPasswordBytes, errProvisionPasswordUnreadable, errProvisionPasswordTooLarge)
	if err != nil {
		return "", err
	}
	raw, trimmed := bytes.CutSuffix(raw, []byte("\r\n"))
	if !trimmed {
		raw = bytes.TrimSuffix(raw, []byte("\n"))
	}
	if len(raw) == 0 {
		return "", errProvisionPasswordEmpty
	}
	return string(raw), nil
}

func readProvisionFile(path string, limit int64, unreadable, tooLarge error) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, unreadable
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	if info.Size() > limit {
		return nil, tooLarge
	}

	file, err := root.Open(name)
	if err != nil {
		return nil, unreadable
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	if info.Size() > limit {
		return nil, tooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, unreadable
	}
	if int64(len(raw)) > limit {
		return nil, tooLarge
	}
	return raw, nil
}
