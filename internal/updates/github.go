package updates

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const githubAPI = "https://api.github.com"

type githubReleaseSource struct {
	owner, repo, tag, pattern string
	assetFamily               string
	assetArch                 string
	api                       string // base API URL; "" means api.github.com (overridable for tests)
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // e.g. "sha256:abc…", may be empty
}

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Assets  []ghAsset `json:"assets"`
}

func (githubReleaseSource) Kind() string { return "github" }

func (s githubReleaseSource) Latest(ctx context.Context) (Release, error) {
	rel, err := s.release(ctx)
	if err != nil {
		return Release{}, err
	}
	asset, err := s.selectAsset(rel.Assets)
	if err != nil {
		return Release{}, err
	}
	return Release{
		Version: rel.TagName,
		URL:     asset.URL,
		SHA256:  strings.TrimPrefix(asset.Digest, "sha256:"),
		Size:    asset.Size,
	}, nil
}

func (s githubReleaseSource) selectAsset(assets []ghAsset) (ghAsset, error) {
	if s.assetFamily == "" {
		return matchByName(assets, s.pattern, func(a ghAsset) string { return a.Name }, "GitHub")
	}
	var selected ghAsset
	for _, asset := range assets {
		matches, err := path.Match(s.pattern, asset.Name)
		if err != nil {
			return ghAsset{}, err
		}
		if !matches || !strings.HasSuffix(strings.ToLower(asset.Name), ".appimage") ||
			AppImageFamily(asset.Name) != s.assetFamily {
			continue
		}
		if arch := architectureInName(asset.Name); s.assetArch != "" && arch != "" && arch != s.assetArch {
			continue
		}
		if selected.Name != "" {
			return ghAsset{}, fmt.Errorf("multiple GitHub release assets match reviewed pattern %q", s.pattern)
		}
		selected = asset
	}
	if selected.Name == "" {
		return ghAsset{}, fmt.Errorf("no GitHub release asset matches reviewed pattern %q", s.pattern)
	}
	return selected, nil
}

func (s githubReleaseSource) release(ctx context.Context) (ghRelease, error) {
	base := s.api
	if base == "" {
		base = githubAPI
	}
	endpoint := fmt.Sprintf("%s/repos/%s/%s/releases/", base, s.owner, s.repo)
	if s.tag == "" || s.tag == "latest" {
		endpoint += "latest"
	} else {
		endpoint += "tags/" + s.tag
	}
	return githubJSON[ghRelease](ctx, endpoint, fmt.Sprintf("query GitHub releases for %s/%s", s.owner, s.repo))
}

func githubJSON[T any](ctx context.Context, endpoint, desc string) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()

	resp, err := httpGetOK(ctx, endpoint, desc, func(req *http.Request) {
		req.Header.Set("Accept", "application/vnd.github+json")
		if tok := githubToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	})
	if err != nil {
		var zero T
		return zero, err
	}
	defer resp.Body.Close()
	return decodeJSON[T](resp.Body, desc)
}

// githubToken returns a personal access token from the environment, used to
// raise the API rate limit. It is never sent to asset download URLs.
func githubToken() string {
	return tokenFromEnv("GH_TOKEN", "GITHUB_TOKEN")
}

// GitHubCandidate is a release asset that still needs a publisher and build review.
type GitHubCandidate struct {
	Repository string
	Tag        string
	Asset      string
	URL        string
	Arch       string
}

type repositorySearch struct {
	Items []struct {
		FullName string `json:"full_name"`
		Private  bool   `json:"private"`
	} `json:"items"`
	Incomplete bool `json:"incomplete_results"`
}

var (
	repoPart         = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	versionInName    = regexp.MustCompile(`(^|[-_. ])v?[0-9]+(?:\.[0-9]+)+(?:[-+][0-9]{8,})?($|[-_.+ ])`)
	buildNumber      = regexp.MustCompile(`(^|[-_. ])[0-9]{8,}($|[-_. ])`)
	packagingToken   = regexp.MustCompile(`(^|[-_. ])(?:appimage|linux)($|[-_. ])`)
	nameParts        = regexp.MustCompile(`[a-z0-9]+`)
	assetArch        = regexp.MustCompile(`(^|[-_. ])(x86[_-]64|amd64|x64|aarch64|arm64|armv7l?|armhf|i[3-6]86|x86|riscv64|loongarch64|ppc64le|s390x)($|[-_. ])`)
	ubuntuAlias      = regexp.MustCompile(`(^|[-_. ])ubu(20|22|24|26)($|[-_. ])`)
	ubuntuVariant    = regexp.MustCompile(` ubuntu(?:20|22|24|26) 04$`)
	ubuntuAssetToken = regexp.MustCompile(`(?i)[-_. ](?:ubu(?:20|22|24|26)|ubuntu(?:20|22|24|26)\.04)(?:$|[-_. ])`)
	portableRevision = regexp.MustCompile(`(\d+\.\d+)-\d+([-_]anylinux\b)`)
	assetVersion     = regexp.MustCompile(`(?i)(^|[-_. ])(v?\d+(?:\.\d+)+(?:[-+]\d+)?|\d{8,})([-_.+ ]|$)`)
	globLiteral      = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`)
)

// AppImageFamily strips packaging and version tokens while keeping build
// variants such as portable, nightly, or ubuntu22.04.
func AppImageFamily(name string) string {
	name = strings.TrimSuffix(strings.ToLower(name), ".appimage")
	name = ubuntuAlias.ReplaceAllString(name, "${1}ubuntu${2}.04${3}")
	name = portableRevision.ReplaceAllString(name, "${1}${2}")
	name = assetArch.ReplaceAllString(name, "${1}${3}")
	name = versionInName.ReplaceAllString(name, "${1}${2}")
	name = buildNumber.ReplaceAllString(name, "${1}${2}")
	name = packagingToken.ReplaceAllString(name, "${1}${2}")
	return strings.Join(nameParts.FindAllString(name, -1), " ")
}

// GitHubSearchFamily excludes packaging qualifiers from the repository query.
// Asset matching still uses the full family.
func GitHubSearchFamily(family string) string {
	search := ubuntuVariant.ReplaceAllString(family, "")
	for _, qualifier := range []string{" anylinux", " portable", " nightly"} {
		search = strings.TrimSuffix(search, qualifier)
	}
	return search
}

// SourceConfig builds a version-independent glob when the asset contains a version.
func (candidate GitHubCandidate) SourceConfig() (Config, error) {
	owner, repo, ok := strings.Cut(candidate.Repository, "/")
	stem := strings.TrimSuffix(candidate.Asset, path.Ext(candidate.Asset))
	family := AppImageFamily(candidate.Asset)
	if !ok || !validRepoPart(owner) || !validRepoPart(repo) || family == "" ||
		!strings.EqualFold(path.Ext(candidate.Asset), ".appimage") {
		return Config{}, fmt.Errorf("invalid reviewed GitHub release asset")
	}
	pattern := globLiteral.Replace(candidate.Asset)
	if variant := ubuntuAssetToken.FindStringIndex(stem); variant != nil {
		pattern = globLiteral.Replace(stem[:variant[0]]) + "*" + globLiteral.Replace(path.Ext(candidate.Asset))
	} else if version := assetVersion.FindStringSubmatchIndex(stem); version != nil {
		pattern = globLiteral.Replace(candidate.Asset[:version[4]]) + "*" + globLiteral.Replace(candidate.Asset[version[5]:])
	}
	return Config{Type: "github", Owner: owner, Repo: repo, Tag: "latest", Pattern: pattern, AssetFamily: family}, nil
}

func architectureInName(name string) string {
	match := assetArch.FindStringSubmatch(strings.ToLower(name))
	if match == nil {
		return ""
	}
	switch match[2] {
	case "amd64", "x64", "x86-64":
		return "x86_64"
	case "aarch64", "arm64":
		return "aarch64"
	case "armv7", "armv7l", "armhf":
		return "armv7"
	case "i386", "i486", "i586", "i686", "x86":
		return "i386"
	default:
		return match[2]
	}
}

// DiscoverGitHub searches public repositories by name and reviews the latest
// stable release metadata. It never requests the asset itself.
func DiscoverGitHub(ctx context.Context, family, arch string) ([]GitHubCandidate, error) {
	return discoverGitHub(ctx, githubAPI, family, arch)
}

func discoverGitHub(ctx context.Context, api, family, arch string) ([]GitHubCandidate, error) {
	search := strings.ReplaceAll(GitHubSearchFamily(family), " ", "-")
	if strings.HasSuffix(family, " anylinux") {
		search += " appimage"
	}
	query := url.Values{
		"q":        {search + " in:name is:public"},
		"per_page": {"5"},
	}
	result, err := githubJSON[repositorySearch](ctx, api+"/search/repositories?"+query.Encode(), "search GitHub repositories")
	if err != nil {
		return nil, err
	}
	var candidates []GitHubCandidate
	var problems []error
	if result.Incomplete {
		problems = append(problems, errors.New("GitHub returned incomplete repository search results"))
	}
	for _, repo := range result.Items {
		owner, name, ok := strings.Cut(repo.FullName, "/")
		if repo.Private || !ok || !validRepoPart(owner) || !validRepoPart(name) {
			continue
		}
		source := githubReleaseSource{api: api, owner: owner, repo: name}
		release, err := source.release(ctx)
		if err != nil {
			var status *httpStatusError
			if errors.As(err, &status) && status.code == http.StatusNotFound {
				continue
			}
			problems = append(problems, err)
			break
		}
		for _, asset := range release.Assets {
			candidate, ok := matchingCandidate(repo.FullName, release.TagName, asset, family, arch)
			if ok {
				candidates = append(candidates, candidate)
			}
		}
	}
	return candidates, errors.Join(problems...)
}

func validRepoPart(part string) bool {
	return part != "." && part != ".." && repoPart.MatchString(part)
}

func matchingCandidate(repo, tag string, asset ghAsset, family, arch string) (GitHubCandidate, bool) {
	if tag == "" || !strings.HasSuffix(strings.ToLower(asset.Name), ".appimage") {
		return GitHubCandidate{}, false
	}
	assetFamily := AppImageFamily(asset.Name)
	// Keep suffix variants visible for a generic local filename. An explicit
	// local variant cannot match an asset missing that variant.
	if assetFamily != family && !strings.HasPrefix(assetFamily, family+" ") {
		return GitHubCandidate{}, false
	}
	machine := architectureInName(asset.Name)
	if machine != "" && machine != arch {
		return GitHubCandidate{}, false
	}
	link, err := url.Parse(asset.URL)
	if err != nil || link.Scheme != "https" || link.Host != "github.com" || link.User != nil ||
		!strings.HasPrefix(strings.ToLower(link.Path), "/"+strings.ToLower(repo)+"/releases/download/") {
		return GitHubCandidate{}, false
	}
	return GitHubCandidate{Repository: repo, Tag: tag, Asset: asset.Name, URL: link.String(), Arch: machine}, true
}
