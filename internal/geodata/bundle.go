package geodata

// BundleDir is relative to the packaged Shine executable.
const BundleDir = "resources/geodata"

var assets = []struct {
	upstream string
	name     string
}{
	{"country-lite.mmdb", "country.mmdb"},
	{"geoip.metadb", "geoip.metadb"},
	{"geosite.dat", "geosite.dat"},
	{"geoip.dat", "geoip.dat"},
	{"GeoLite2-ASN.mmdb", "ASN.mmdb"},
	{"BundleMRS.7z", "BundleMRS.7z"},
}
