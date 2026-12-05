package desktop

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
)

// Options receives the already resolved profile path and the bound local URL.
// The host never owns configuration, models, inference or conversation data.
type Options struct {
	URL        string
	ProfileDir string
}

func (o Options) validate() error {
	parsed, err := url.Parse(o.URL)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("desktop URL must be a local HTTP origin")
	}
	address := net.ParseIP(parsed.Hostname())
	if address == nil || !address.IsLoopback() || parsed.Port() == "" || parsed.Path != "" {
		return fmt.Errorf("desktop mode requires a loopback listen address")
	}
	if !filepath.IsAbs(o.ProfileDir) {
		return fmt.Errorf("desktop profile must be a resolved absolute path")
	}
	return nil
}
