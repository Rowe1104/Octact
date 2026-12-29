package main

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"octact/core/ports"
)

var _ ports.UpdateProxy = platform{}

var (
	winHTTP        = windows.NewLazySystemDLL("winhttp.dll")
	ieConfig       = winHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	httpOpen       = winHTTP.NewProc("WinHttpOpen")
	httpTimeouts   = winHTTP.NewProc("WinHttpSetTimeouts")
	httpProxy      = winHTTP.NewProc("WinHttpGetProxyForUrl")
	httpClose      = winHTTP.NewProc("WinHttpCloseHandle")
	proxyFree      = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
	errSystemProxy = errors.New("Windows proxy unavailable")
)

// The returned strings belong to WinHTTP and must be GlobalFree'd.
type ieProxyConfig struct {
	AutoDetect               int32
	ConfigURL, Proxy, Bypass *uint16
}
type autoOptions struct {
	Flags, DetectFlags       uint32
	ConfigURL                *uint16
	Reserved                 uintptr
	ReservedFlags, AutoLogon uint32
}
type proxyInfo struct {
	Access        uint32
	Proxy, Bypass *uint16
}

func freeConfig(values ...*uint16) {
	for _, p := range values {
		if p != nil {
			proxyFree.Call(uintptr(unsafe.Pointer(p)))
		}
	}
}

func (platform) UpdateProxy(ctx context.Context, u *url.URL) (*url.URL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var cfg ieProxyConfig
	if ok, _, errno := ieConfig.Call(uintptr(unsafe.Pointer(&cfg))); ok == 0 {
		if errno == windows.ERROR_FILE_NOT_FOUND {
			return nil, nil
		}
		return nil, errSystemProxy
	}
	defer freeConfig(cfg.ConfigURL, cfg.Proxy, cfg.Bypass)
	if cfg.ConfigURL != nil || cfg.AutoDetect != 0 {
		proxy, err := autoProxy(u, cfg.ConfigURL)
		if err == nil {
			return proxy, nil
		}
		if cfg.Proxy == nil && cfg.ConfigURL != nil {
			return nil, errSystemProxy
		}
	}
	return selectProxy(u, windows.UTF16PtrToString(cfg.Proxy), windows.UTF16PtrToString(cfg.Bypass))
}

func autoProxy(u *url.URL, pac *uint16) (*url.URL, error) {
	// Resolve the PAC against the current request. Do not send logged-in
	// credentials to the PAC server, or keep sessions across VPN changes.
	session, _, _ := httpOpen.Call(0, 1, 0, 0, 0)
	if session == 0 {
		return nil, errSystemProxy
	}
	defer httpClose.Call(session)
	httpTimeouts.Call(session, 3000, 3000, 3000, 3000)
	options := autoOptions{Flags: 1, DetectFlags: 3} // WPAD, DHCP and DNS
	if pac != nil {
		options = autoOptions{Flags: 2, ConfigURL: pac}
	}
	address, err := windows.UTF16PtrFromString(u.String())
	if err != nil {
		return nil, errSystemProxy
	}
	var result proxyInfo
	ok, _, _ := httpProxy.Call(session, uintptr(unsafe.Pointer(address)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&result)))
	if ok == 0 {
		return nil, errSystemProxy
	}
	defer freeConfig(result.Proxy, result.Bypass)
	if result.Access == 1 {
		return nil, nil
	}
	if result.Access != 3 || result.Proxy == nil {
		return nil, errSystemProxy
	}
	return selectProxy(u, windows.UTF16PtrToString(result.Proxy), windows.UTF16PtrToString(result.Bypass))
}

func selectProxy(u *url.URL, proxies, bypass string) (*url.URL, error) {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	for _, rule := range strings.FieldsFunc(strings.ToLower(bypass), func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
		if rule == "<local>" && !strings.ContainsAny(host, ".:") {
			return nil, nil
		}
		if scheme, rest, ok := strings.Cut(rule, "://"); ok {
			if scheme != u.Scheme {
				continue
			}
			rule = rest
		}
		for _, name := range []string{host, host + ":" + port} {
			if matched, _ := path.Match(rule, name); matched {
				return nil, nil
			}
		}
	}
	endpoint := ""
	for _, item := range strings.FieldsFunc(proxies, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' }) {
		scheme, value, scoped := strings.Cut(item, "=")
		if scoped && strings.EqualFold(scheme, u.Scheme) {
			endpoint = value
			break
		}
		if !scoped && endpoint == "" {
			endpoint = item
		}
	}
	if endpoint == "" || strings.EqualFold(endpoint, "DIRECT") {
		return nil, nil
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "http://" + endpoint
	}
	p, err := url.Parse(endpoint)
	if err != nil || p.Hostname() == "" || p.User != nil || p.RawQuery != "" || p.Fragment != "" || p.Path != "" && p.Path != "/" {
		return nil, errSystemProxy
	}
	switch p.Scheme {
	case "http", "https", "socks5", "socks5h":
		return p, nil
	}
	return nil, errSystemProxy
}
