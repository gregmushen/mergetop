package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const ExampleURL = "https://github.com/gregmushen/mergetop/blob/main/config.example.yaml"

type Config struct {
	Queue                       QueueSource
	Codex                       *CodexSource
	Location                    *time.Location
	RefreshInterval, StaleAfter time.Duration
	Projects                    []Project
}

type QueueSource struct {
	Gist, File, URL string
}

func (q QueueSource) Enabled() bool { return q != (QueueSource{}) }

type CodexSource struct {
	SessionsDir string
}

type Project struct {
	Name  string
	Repos []string
}

func (c Config) AllRepos() []string {
	var repos []string
	seen := map[string]bool{}
	for _, p := range c.Projects {
		for _, r := range p.Repos {
			if !seen[r] {
				seen[r] = true
				repos = append(repos, r)
			}
		}
	}
	return repos
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+$`)

func DefaultPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("cannot resolve the config directory. Set XDG_CONFIG_HOME or use --config")
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "mergetop", "config.yaml"), nil
}

func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf(`config file missing at %s
Create it with this minimal config:

# Replace example-org/widgets with your GitHub repository.
# timezone: UTC  # Omit to use your system timezone.
projects:
  Example:
    repositories:
      - example-org/widgets

See config.example.yaml at %s or try mergetop --demo.`, path, ExampleURL)
	}
	if err != nil {
		return Config{}, err
	}
	var raw struct {
		Timezone string
		Queue    yaml.Node
		Codex    yaml.Node
		Refresh  string `yaml:"refresh_interval"`
		Stale    string `yaml:"stale_after"`
		Projects map[string]struct{ Repositories []string }
	}
	raw.Refresh = "5m"
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && err != io.EOF {
		return Config{}, err
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return Config{}, errors.New("expected a single YAML document")
	}
	if len(raw.Projects) == 0 {
		return Config{}, errors.New("projects: at least one project is required")
	}

	loc := time.Local
	if raw.Timezone != "" {
		loc, err = time.LoadLocation(raw.Timezone)
		if err != nil {
			return Config{}, fmt.Errorf("timezone %q: %w", raw.Timezone, err)
		}
	}
	refresh, err := time.ParseDuration(raw.Refresh)
	if err != nil || refresh < 30*time.Second {
		return Config{}, fmt.Errorf("refresh_interval %q: expected a duration of at least 30s", raw.Refresh)
	}
	stale := 3 * refresh
	if raw.Stale != "" {
		stale, err = time.ParseDuration(raw.Stale)
		if err != nil || stale <= 0 {
			return Config{}, fmt.Errorf("stale_after %q: expected a positive duration", raw.Stale)
		}
	} else if stale/3 != refresh {
		return Config{}, fmt.Errorf("refresh_interval %q: default stale_after overflows", raw.Refresh)
	}
	queue, err := readQueueSource(raw.Queue, path)
	if err != nil {
		return Config{}, err
	}
	codex, err := readCodexSource(raw.Codex, path)
	if err != nil {
		return Config{}, err
	}
	c := Config{Queue: queue, Codex: codex, Location: loc, RefreshInterval: refresh, StaleAfter: stale}

	// Read project order from the YAML mapping after validating its fields.
	var ordered struct{ Projects yaml.Node }
	if err := yaml.Unmarshal(b, &ordered); err != nil {
		return Config{}, err
	}
	mapping := &ordered.Projects
	if mapping.Kind == yaml.AliasNode {
		mapping = mapping.Alias
	}
	repoNames := map[string]string{}
	for i := 0; i < len(mapping.Content); i += 2 {
		name := mapping.Content[i].Value
		repos, ok := raw.Projects[name]
		if !ok {
			return Config{}, errors.New("projects: expected a mapping of project names")
		}
		if strings.TrimSpace(name) == "" || len(repos.Repositories) == 0 {
			return Config{}, fmt.Errorf("projects.%s: expected a project name and at least one repository", name)
		}
		project := Project{Name: name}
		seen := map[string]bool{}
		for _, r := range repos.Repositories {
			if !repoName.MatchString(r) || strings.HasSuffix(r, "/.") || strings.HasSuffix(r, "/..") {
				return Config{}, fmt.Errorf("projects.%s.repositories: invalid repository %q, expected owner/name", name, r)
			}
			key := strings.ToLower(r)
			if seen[key] {
				return Config{}, fmt.Errorf("projects.%s.repositories: duplicate repository %q", name, r)
			}
			seen[key] = true
			if _, ok := repoNames[key]; !ok {
				repoNames[key] = r
			}
			project.Repos = append(project.Repos, repoNames[key])
		}
		c.Projects = append(c.Projects, project)
	}
	return c, nil
}

func readCodexSource(node yaml.Node, path string) (*CodexSource, error) {
	if node.Kind == 0 {
		return nil, nil
	}
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	if node.Kind != yaml.MappingNode || (len(node.Content) != 0 &&
		(len(node.Content) != 2 || node.Content[0].Value != "sessions_dir")) {
		return nil, errors.New("codex: expected a mapping with optional sessions_dir")
	}
	if len(node.Content) == 0 {
		return &CodexSource{}, nil
	}
	value := node.Content[1]
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" || strings.TrimSpace(value.Value) == "" {
		return nil, errors.New("codex.sessions_dir: expected a nonempty path")
	}
	dir := value.Value
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(path), dir)
	}
	return &CodexSource{SessionsDir: dir}, nil
}

func readQueueSource(node yaml.Node, path string) (QueueSource, error) {
	if node.Kind == 0 {
		return QueueSource{}, nil
	}
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 {
		return QueueSource{}, errors.New("queue: configure exactly one of gist, file, or url")
	}
	value := node.Content[1]
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" || strings.TrimSpace(value.Value) == "" {
		return QueueSource{}, errors.New("queue: expected a nonempty string")
	}
	s := value.Value
	switch node.Content[0].Value {
	case "gist":
		return QueueSource{Gist: s}, nil
	case "file":
		if !filepath.IsAbs(s) {
			s = filepath.Join(filepath.Dir(path), s)
		}
		return QueueSource{File: s}, nil
	case "url":
		if _, err := HTTPSURL(s); err != nil {
			return QueueSource{}, fmt.Errorf("queue.url: %w", err)
		}
		return QueueSource{URL: s}, nil
	default:
		return QueueSource{}, errors.New("queue: configure exactly one of gist, file, or url")
	}
}

func HTTPSURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || !IsHTTPS(u) {
		return nil, errors.New("expected an HTTPS URL without userinfo")
	}
	return u, nil
}

func IsHTTPS(u *url.URL) bool {
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}
