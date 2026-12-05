package geodata

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// ResourceStatus describes the independently inspected on-disk state of one Mihomo Geo database.
type ResourceStatus struct {
	Key      string
	Label    string
	Filename string
	Path     string
	Exists   bool
	Size     int64
	ModTime  time.Time
	Err      string
}

type geoSpec struct {
	key        string
	label      string
	candidates []string
}

var inspectedSpecs = []geoSpec{
	{key: "geoip", label: "GeoIP", candidates: []string{"geoip.dat"}},
	{key: "geoip-metadb", label: "GeoIP MetaDB", candidates: []string{"geoip.metadb"}},
	{key: "geosite", label: "GeoSite", candidates: []string{"geosite.dat"}},
	{key: "geolite", label: "GeoLite", candidates: []string{"country.mmdb", "Country.mmdb"}},
	{key: "asn", label: "ASN", candidates: []string{"ASN.mmdb", "GeoLite2-ASN.mmdb"}},
}

// InspectStatus checks the on-disk state of GeoIP, GeoSite, GeoLite, and ASN files inside workDir.
// This inspects local filesystem metadata directly and never triggers POST /configs/geo.
func InspectStatus(workDir string) []ResourceStatus {
	out := make([]ResourceStatus, 0, len(inspectedSpecs))
	for _, spec := range inspectedSpecs {
		item := ResourceStatus{
			Key:      spec.key,
			Label:    spec.label,
			Filename: spec.candidates[0],
		}
		if workDir != "" {
			item.Path = filepath.Join(workDir, spec.candidates[0])
			for _, candidate := range spec.candidates {
				p := filepath.Join(workDir, candidate)
				info, err := os.Stat(p)
				if err == nil {
					if info.Mode().IsRegular() {
						item.Filename = candidate
						item.Path = p
						item.Exists = true
						item.Size = info.Size()
						item.ModTime = info.ModTime()
						item.Err = ""
						break
					}
					item.Filename = candidate
					item.Path = p
					item.Err = "目标路径不是普通文件"
					break
				}
				if !errors.Is(err, os.ErrNotExist) {
					item.Filename = candidate
					item.Path = p
					item.Err = err.Error()
					break
				}
			}
		}
		out = append(out, item)
	}
	return out
}
