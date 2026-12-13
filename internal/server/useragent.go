package server

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/meoyawn/duckfunnel/internal/openapi"
)

const (
	osIOS     = string(openapi.SystemIos)
	osAndroid = string(openapi.SystemAndroid)
	osMacOS   = string(openapi.SystemMacos)
	osWindows = string(openapi.SystemWindows)
	osLinux   = string(openapi.SystemLinux)
	osChrome  = string(openapi.SystemChromeos)

	devicePhone   = string(openapi.DevicePhone)
	deviceTablet  = string(openapi.DeviceTablet)
	deviceDesktop = string(openapi.DeviceDesktop)
	deviceTV      = string(openapi.DeviceTv)
	deviceOther   = string(openapi.DeviceOther)
)

var devices = []string{devicePhone, deviceTablet, deviceDesktop, deviceTV, deviceOther}

// televisions and others are parts of the user agents of what is neither a computer nor in a hand. They go first: a
// television says it runs Android or Linux, and a console that it runs Windows.
var (
	televisions = []string{
		"SmartTV", "SMART-TV", "Smart-TV", "HbbTV", "Web0S", "GoogleTV", "Android TV", "AndroidTV", "CrKey",
		"AppleTV", "Roku", "BRAVIA", "Viera", "; AFT",
	}
	others = []string{"PlayStation", "Xbox", "Nintendo", "OculusBrowser"}
)

// agent is what a browser says it is.
type agent struct{ os, browser, device string }

// bots are parts of the user agents of programs; people's browsers have none of them.
var bots = []string{
	"bot", "crawl", "spider", "slurp", "curl/", "wget/", "python", "headless", "lighthouse", "pagespeed", "monitor",
	"uptime", "preview", "facebookexternalhit", "embedly", "scrapy", "httpclient", "java/", "go-http-client", "axios",
	"node-fetch", "okhttp", "phantomjs", "puppeteer", "playwright", "pingdom", "gptbot", "archiver", "validator",
	"feedfetcher", "google-read-aloud", "chrome-lighthouse", "bytespider", "dataprovider", "semrush", "ahrefs",
}

func isBot(userAgent string) bool { return containsAny(strings.ToLower(userAgent), bots) }

// reviewerNetworks are automated app-store test farms (Apple Inc. AS714 LEGACO-139-178-128-0, which runs every
// uploaded TestFlight build — never consumer iPhones, iCloud Private Relay or corporate office Wi-Fi). Dropping
// public-client events from them keeps release uploads out of DAU and funnels while server clients (sign-ups,
// payments) are unaffected.
var reviewerNetworks = []netip.Prefix{
	netip.MustParsePrefix("139.178.128.0/17"),
}

func isReviewerAddress(address string) bool {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, network := range reviewerNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseAgent(userAgent string) agent {
	return agent{agentOS(userAgent), agentBrowser(userAgent), agentDevice(userAgent)}
}

func agentOS(userAgent string) string {
	for _, each := range [][2]string{
		{"iPhone", osIOS},
		{"iPad", osIOS},
		{"iPod", osIOS},
		{"Android", osAndroid},
		{"CrOS", osChrome},
		{"Windows", osWindows},
		{"Macintosh", osMacOS},
		{"Mac OS X", osMacOS},
		{"Linux", osLinux},
	} {
		if strings.Contains(userAgent, each[0]) {
			return each[1]
		}
	}
	return ""
}

// agentBrowser looks for the newcomers first: every browser also claims to be the older ones.
func agentBrowser(userAgent string) string {
	for _, each := range [][2]string{
		{"Edg", "edge"},
		{"OPR/", "opera"},
		{"YaBrowser", "yandex"},
		{"SamsungBrowser", "samsung"},
		{"Vivaldi", "vivaldi"},
		{"DuckDuckGo", "duckduckgo"},
		{"FxiOS", "firefox"},
		{"Firefox", "firefox"},
		{"CriOS", "chrome"},
		{"Chrome", "chrome"},
		{"Safari", "safari"},
	} {
		if strings.Contains(userAgent, each[0]) {
			return each[1]
		}
	}
	return ""
}

func agentDevice(userAgent string) string {
	switch {
	case containsAny(userAgent, televisions):
		return deviceTV
	case containsAny(userAgent, others):
		return deviceOther
	case strings.Contains(userAgent, "iPad"), strings.Contains(userAgent, "Tablet"),
		strings.Contains(userAgent, "Android") && !strings.Contains(userAgent, "Mobile"):
		return deviceTablet
	case strings.Contains(userAgent, "iPhone"), strings.Contains(userAgent, "iPod"),
		strings.Contains(userAgent, "Mobile"):
		return devicePhone
	case userAgent == "":
		return ""
	default:
		return deviceDesktop
	}
}

func containsAny(text string, parts []string) bool {
	for _, part := range parts {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

// settle fills in the device and the system from each other. A computer's system is only on a computer; a phone's is on
// tablets too. A Mac is never a tablet: one that says it is, is an iPad, whose Safari says it is a Mac.
func settle(system, device string) (string, string) {
	switch {
	case device == "" && slices.Contains([]string{osMacOS, osWindows, osLinux, osChrome}, system):
		return system, deviceDesktop
	case device == deviceTablet && system == osMacOS:
		return osIOS, device
	default:
		return system, device
	}
}
