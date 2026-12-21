package netmode

import (
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
)

const (
	Direct = "direct"
	Proxy  = "proxy"
)

type Transport struct {
	direct http.RoundTripper
	proxy  http.RoundTripper
	mode   atomic.Bool
}

func New(mode, proxyAddr string) (*Transport, error) {
	direct := http.DefaultTransport.(*http.Transport).Clone()
	transport := &Transport{direct: direct}

	if proxyAddr != "" {
		proxyURL, err := url.Parse(proxyAddr)
		if err != nil {
			return nil, err
		}
		proxied := direct.Clone()
		proxied.Proxy = http.ProxyURL(proxyURL)
		transport.proxy = proxied
	}
	if err := transport.Set(mode); err != nil {
		return nil, err
	}
	return transport, nil
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.mode.Load() {
		return t.proxy.RoundTrip(req)
	}
	return t.direct.RoundTrip(req)
}

func (t *Transport) Set(mode string) error {
	switch mode {
	case Direct:
		t.mode.Store(false)
	case Proxy:
		if t.proxy == nil {
			return errors.New("proxy is not configured")
		}
		t.mode.Store(true)
	default:
		return errors.New("mode must be direct or proxy")
	}
	return nil
}

func (t *Transport) Mode() string {
	if t.mode.Load() {
		return Proxy
	}
	return Direct
}
