package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"gopkg.in/yaml.v3"
)

const githubURL = "https://github.com/"
const catalogIconURL = "https://cdn.jsdelivr.net/gh/"

var catalogRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var catalogManifest = regexp.MustCompile(`^Apps/[A-Za-z0-9_.-]+/docker-compose\.ya?ml$`)

type upstream struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}

type sourcePath struct {
	Repository string `json:"repository"`
	Source     string `json:"source"`
}

type catalogEntry struct {
	ID      string `json:"id"`
	Compose string `json:"compose"`
	sourcePath
	Title       string `json:"title,omitempty"`
	Tagline     string `json:"tagline,omitempty"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

type skippedEntry struct {
	sourcePath
	Reason string `json:"reason"`
}

type catalogIndex[T any] struct {
	Upstream  upstream   `json:"upstream"`
	Upstreams []upstream `json:"upstreams"`
	Apps      []T        `json:"apps"`
}

func generateCatalog(output string, checkouts []string, report io.Writer) error {
	if err := os.Mkdir(output, 0755); err != nil {
		return fmt.Errorf("create a new catalog output directory: %w", err)
	}
	sources := make([]upstream, 0, len(checkouts))
	accepted := []catalogEntry{}
	skipped := []skippedEntry{}
	seen := make(map[string]string)
	for _, dir := range checkouts {
		remote, err := catalogGit(dir, "remote", "get-url", "origin")
		if err != nil {
			return err
		}
		repo, ok := strings.CutPrefix(strings.TrimSuffix(strings.TrimSpace(string(remote)), ".git"), githubURL)
		if !ok || !catalogRepository.MatchString(repo) {
			return fmt.Errorf("%s: expected an HTTPS GitHub origin", dir)
		}
		revision, err := catalogGit(dir, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		commit := strings.TrimSpace(string(revision))
		files, err := catalogGit(dir, "ls-tree", "-r", "-z", commit, "Apps")
		if err != nil {
			return err
		}
		sources = append(sources, upstream{Repository: githubURL + repo, Commit: commit})
		licensePath := "licenses/" + strings.ReplaceAll(repo, "/", "-") + ".txt"
		license, err := catalogGit(dir, "show", commit+":LICENSE")
		if err != nil {
			return err
		}
		if err := writeCatalogFile(output, licensePath, license); err != nil {
			return err
		}
		tracked := make(map[string]bool)
		var paths []string
		for record := range strings.SplitSeq(string(files), "\x00") {
			info, file, _ := strings.Cut(record, "\t")
			fields := strings.Fields(info)
			if len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") {
				continue
			}
			tracked[file] = true
			if catalogManifest.MatchString(file) {
				paths = append(paths, file)
			}
		}
		for _, source := range paths {
			origin := sourcePath{Repository: githubURL + repo, Source: source}
			id, err := compose.Slug(path.Base(path.Dir(source)))
			if err != nil {
				skipped = append(skipped, skippedEntry{origin, err.Error()})
				continue
			}
			if prior, exists := seen[id]; exists {
				skipped = append(skipped, skippedEntry{origin, fmt.Sprintf("duplicate app ID %q; using %s", id, prior)})
				continue
			}
			object := commit + ":" + source
			sizeText, err := catalogGit(dir, "cat-file", "-s", object)
			if err != nil {
				return err
			}
			size, err := strconv.ParseInt(strings.TrimSpace(string(sizeText)), 10, 64)
			if err != nil {
				return fmt.Errorf("%s: invalid Git blob size: %w", source, err)
			}
			if size > compose.MaxCatalogComposeSize {
				skipped = append(skipped, skippedEntry{origin, "template exceeds 1 MiB"})
				continue
			}
			input, err := catalogGit(dir, "show", object)
			if err != nil {
				return err
			}
			template, err := compose.SanitizeCatalogTemplate(id, input)
			if errors.Is(err, compose.ErrIncompatibleCatalogCompose) {
				skipped = append(skipped, skippedEntry{origin, err.Error()})
				continue
			}
			if err != nil {
				return err
			}
			entry := catalogEntry{ID: id, Compose: "apps/" + id + "/docker-compose.yml", sourcePath: origin}
			if err := entry.readMetadata(template, repo, commit, tracked); err != nil {
				return fmt.Errorf("%s: %w", source, err)
			}
			header := fmt.Sprintf("# Adapted by FloatLab from %s at %s.\n# Source: %s\n# Modified by the FloatLab Compose catalog sanitizer. See %s.\n", repo, commit, source, licensePath)
			content := append([]byte(header), template...)
			if len(content) > compose.MaxCatalogComposeSize {
				skipped = append(skipped, skippedEntry{origin, "published template with attribution exceeds 1 MiB"})
				continue
			}
			if err := writeCatalogFile(output, entry.Compose, content); err != nil {
				return err
			}
			accepted = append(accepted, entry)
			seen[id] = repo + "/" + source
		}
	}
	for name, index := range map[string]any{
		"index.json":   catalogIndex[catalogEntry]{sources[0], sources, accepted},
		"skipped.json": catalogIndex[skippedEntry]{sources[0], sources, skipped},
	} {
		data, err := json.MarshalIndent(index, "", "  ")
		if err != nil {
			return err
		}
		if name == "index.json" && len(data)+1 > compose.MaxCatalogComposeSize {
			return errors.New("catalog index exceeds 1 MiB")
		}
		if err := writeCatalogFile(output, name, append(data, '\n')); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(report, "Processed %d templates: %d accepted, %d skipped.\n", len(accepted)+len(skipped), len(accepted), len(skipped))
	return err
}

func (entry *catalogEntry) readMetadata(template []byte, repo, commit string, tracked map[string]bool) error {
	var document struct {
		Metadata any `yaml:"x-casaos"`
	}
	if err := yaml.Unmarshal(template, &document); err != nil {
		return err
	}
	metadata, _ := document.Metadata.(map[string]any)
	entry.Title = catalogText(metadata["title"])
	entry.Tagline = catalogText(metadata["tagline"])
	description, _, _ := strings.Cut(catalogText(metadata["description"]), "\n\n")
	entry.Description = strings.Join(strings.Fields(description), " ")
	entry.Category = catalogText(metadata["category"])
	base := catalogIconURL + repo + "@"
	if icon, ok := strings.CutPrefix(catalogText(metadata["icon"]), base); ok {
		_, file, _ := strings.Cut(icon, "/")
		directory := path.Dir(entry.Source)
		if !strings.EqualFold(path.Dir(file), directory) {
			return nil
		}
		file = path.Join(directory, path.Base(file))
		ext := path.Ext(file)
		if tracked[file] && (ext == ".svg" || ext == ".png") {
			entry.Icon = base + commit + "/" + file
		}
	}
	return nil
}

func catalogText(value any) string {
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	if localized, ok := value.(map[string]any); ok {
		for _, locale := range []string{"en_US", "en_GB", "en"} {
			if text, ok := localized[locale].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

func catalogGit(dir string, args ...string) ([]byte, error) {
	output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("%s: git %s: %w", dir, strings.Join(args, " "), err)
	}
	return output, nil
}

func writeCatalogFile(output, name string, data []byte) error {
	file := filepath.Join(output, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return err
	}
	return os.WriteFile(file, data, 0644)
}
