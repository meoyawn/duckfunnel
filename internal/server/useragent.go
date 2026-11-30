package server

import (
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

	devicePhone   = "phone"
	deviceTablet  = "tablet"
	deviceDesktop = "desktop"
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

func isBot(userAgent string) bool {
	lower := strings.ToLower(userAgent)
	for _, part := range bots {
		if strings.Contains(lower, part) {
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
