package clusterinfo

import (
	"encoding/json"
	"strings"

	"github.com/lavieAll/elasticvue/cli/internal/util"
)

const (
	DistributionElasticsearch = "elasticsearch"
	DistributionOpenSearch    = "opensearch"
	DistributionUnknown       = "unknown"

	LatestElasticsearchVersion     = "9.0.0"
	OpenSearchElasticsearchVersion = "7.10.2"
	flavorServerless               = "serverless"
	flavorDefault                  = "default"
)

var SupportedMajorVersions = []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}
var SupportedOpenSearchMajorVersions = []string{"1", "2", "3"}

type Info struct {
	ClusterName  string `json:"clusterName"`
	Version      string `json:"version"`
	MajorVersion string `json:"majorVersion"`
	Distribution string `json:"distribution"`
	Flavor       string `json:"flavor"`
}

func text(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		return util.StringValue(v)
	default:
		return ""
	}
}

func parseMajorVersion(version string) string {
	parts := strings.SplitN(version, ".", 2)
	if len(parts) == 0 {
		return ""
	}
	major := 0
	for _, r := range parts[0] {
		if r < '0' || r > '9' {
			break
		}
		major = major*10 + int(r-'0')
	}
	if major == 0 && (len(parts[0]) == 0 || parts[0][0] < '0' || parts[0][0] > '9') {
		return ""
	}
	return parts[0]
}

func Parse(body map[string]any) Info {
	versionObject, ok := body["version"].(map[string]any)
	if !ok {
		versionObject = nil
	}

	version := text(body["version"])
	if versionObject != nil {
		version = text(versionObject["number"])
	}

	distribution := DistributionUnknown
	if versionObject != nil {
		distribution = strings.ToLower(text(versionObject["distribution"]))
		if distribution == "" {
			if text(versionObject["number"]) != "" {
				distribution = DistributionElasticsearch
			} else {
				distribution = DistributionUnknown
			}
		}
	}

	flavor := flavorDefault
	if versionObject != nil && text(versionObject["build_flavor"]) == flavorServerless {
		flavor = flavorServerless
	}

	clusterName := text(body["cluster_name"])
	if clusterName == "" {
		clusterName = text(body["name"])
	}

	return Info{
		ClusterName:  clusterName,
		Version:      version,
		MajorVersion: parseMajorVersion(version),
		Distribution: distribution,
		Flavor:       flavor,
	}
}

func IsElasticsearch(distribution string) bool {
	return distribution == "" || distribution == DistributionElasticsearch
}

func IsOpenSearch(distribution string) bool {
	return distribution == DistributionOpenSearch
}

func IsSupportedDistribution(distribution string) bool {
	if distribution == "" || distribution == DistributionUnknown {
		return true
	}
	return IsElasticsearch(distribution) || IsOpenSearch(distribution)
}

func IsSupportedVersion(info Info) bool {
	if info.MajorVersion == "" {
		return true
	}
	if IsOpenSearch(info.Distribution) {
		return contains(SupportedOpenSearchMajorVersions, info.MajorVersion)
	}
	if IsElasticsearch(info.Distribution) {
		return contains(SupportedMajorVersions, info.MajorVersion)
	}
	return true
}

func CompatibleVersion(info Info) string {
	if IsOpenSearch(info.Distribution) {
		return OpenSearchElasticsearchVersion
	}
	if IsElasticsearch(info.Distribution) {
		return info.Version
	}
	return LatestElasticsearchVersion
}

func ProductName(distribution string) string {
	if IsOpenSearch(distribution) {
		return "OpenSearch"
	}
	if IsElasticsearch(distribution) {
		return "Elasticsearch"
	}
	if distribution == DistributionUnknown {
		return ""
	}
	if distribution == "" {
		return ""
	}
	return strings.ToUpper(distribution[:1]) + distribution[1:]
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
