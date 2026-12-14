package server

import (
	"cmp"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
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

	browserSafari       = "safari"
	safariSyncedOSMajor = 26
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
type agent struct{ os, osVersion, browser, device string }

var (
	reNumericVersion = regexp.MustCompile(`^(?:version\s+)?(\d{1,3})(?:\.(\d{1,2}))?(?:\.\d+)?(?:\s*\([^)]*\))?$`)
	reChromeOSVer    = regexp.MustCompile(`^(\d{1,5})(?:\.(\d{1,2}))?(?:\.\d+)*$`)
	reLinuxDistro    = regexp.MustCompile(`^([a-z][a-z0-9_-]{0,19})(?:\s+(\d{1,3}(?:\.\d{1,2})?))?$`)
	reBrowserName    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	reIOSOS          = regexp.MustCompile(`CPU (?:iPhone )?OS (\d+)(?:[_.](\d+))?`)
	reSafariVersion  = regexp.MustCompile(`Version/(\d{1,3})(?:\.(\d{1,2}))?`)
	reAndroidVer     = regexp.MustCompile(`Android (\d{1,2})(?:\.(\d{1,2}))?`)
	reMacOSXVer      = regexp.MustCompile(`Mac OS X (\d{1,2})[_.](\d{1,2})`)
	reWindowsNT      = regexp.MustCompile(`Windows NT (\d+)\.(\d+)`)
	reChromeOSAgent  = regexp.MustCompile(`CrOS \S+ (\d{1,5})`)
)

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

// resolveClient resolves system, coarse OS version, browser and device from explicit client fields and user_agent.
func resolveClient(userAgent, osName, osVersion, browser, device string) agent {
	out := agent{
		os:      osName,
		browser: cleanBrowser(browser),
		device:  device,
	}
	if userAgent != "" {
		out.browser = cmp.Or(out.browser, agentBrowser(userAgent))
		out.os = cmp.Or(out.os, agentOS(userAgent))
		out.device = cmp.Or(out.device, agentDevice(userAgent))
	}
	out.os, out.device = settle(out.os, out.device)
	out.osVersion = cleanOSVersion(out.os, osVersion)
	if out.osVersion == "" && userAgent != "" {
		out.osVersion = parseAgentOSVersion(userAgent, out.os, out.browser)
	}
	return out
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
		{"Safari", browserSafari},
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

func cleanBrowser(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(cut(raw, maxVersion)))
	if !reBrowserName.MatchString(cleaned) {
		return ""
	}
	return cleaned
}

// cleanOSVersion keeps only coarse, low-entropy OS release values and drops vendor build fingerprints.
func cleanOSVersion(system, raw string) string {
	cleaned := strings.Join(strings.Fields(strings.ToLower(cut(raw, maxVersion))), " ")
	if cleaned == "" {
		return ""
	}
	if system == osLinux {
		return cleanLinuxVersion(cleaned)
	}
	if system == osChrome {
		if match := reChromeOSVer.FindStringSubmatch(cleaned); match != nil {
			return match[1]
		}
		return ""
	}
	if match := reNumericVersion.FindStringSubmatch(cleaned); match != nil {
		return formatMajorMinor(match[1], match[2])
	}
	return ""
}

func cleanLinuxVersion(cleaned string) string {
	if match := reNumericVersion.FindStringSubmatch(cleaned); match != nil {
		return formatMajorMinor(match[1], match[2])
	}
	if match := reLinuxDistro.FindStringSubmatch(cleaned); match != nil {
		if match[2] == "" {
			return match[1]
		}
		return match[1] + " " + match[2]
	}
	return ""
}

func formatMajorMinor(major, minor string) string {
	if minor == "" || minor == "0" {
		return major
	}
	return major + "." + minor
}

// parseAgentOSVersion reads a coarse OS version from user_agent after system and device have settled, skipping frozen
// placeholder tokens such as macOS 10_15_7, Windows NT 10.0 and Chromium's reduced Android 10; K.
func parseAgentOSVersion(userAgent, system, browser string) string {
	switch system {
	case osIOS:
		return parseIOSAgentVersion(userAgent, browser)
	case osAndroid:
		return parseAndroidAgentVersion(userAgent)
	case osMacOS:
		return parseMacOSAgentVersion(userAgent)
	case osWindows:
		return parseWindowsAgentVersion(userAgent)
	case osChrome:
		if match := reChromeOSAgent.FindStringSubmatch(userAgent); match != nil {
			return match[1]
		}
	}
	return ""
}

func parseIOSAgentVersion(userAgent, browser string) string {
	if match := reIOSOS.FindStringSubmatch(userAgent); match != nil {
		major, minor := match[1], match[2]
		// Starting with iOS 26, Safari freezes CPU OS at 18_6/18_7 while Version/ carries the iOS release.
		if major == "18" && (minor == "6" || minor == "7") && browser == browserSafari {
			if safariMajor, safariVer := safariRelease(userAgent); safariMajor >= safariSyncedOSMajor {
				return safariVer
			}
		}
		return formatMajorMinor(major, minor)
	}
	// iPadOS Desktop Mode says Macintosh, settled to iOS when device is tablet.
	if strings.Contains(userAgent, "Macintosh") && browser == browserSafari {
		_, safariVer := safariRelease(userAgent)
		return safariVer
	}
	return ""
}

func safariRelease(userAgent string) (int, string) {
	if containsAny(userAgent, []string{"CriOS", "FxiOS", "EdgiOS"}) || !strings.Contains(userAgent, "Safari") {
		return 0, ""
	}
	match := reSafariVersion.FindStringSubmatch(userAgent)
	if match == nil {
		return 0, ""
	}
	major, _ := strconv.Atoi(match[1])
	return major, formatMajorMinor(match[1], match[2])
}

func parseAndroidAgentVersion(userAgent string) string {
	if strings.Contains(userAgent, "; Android 10; K)") || strings.Contains(userAgent, "; Android 10; K;") {
		return ""
	}
	match := reAndroidVer.FindStringSubmatch(userAgent)
	if match == nil {
		return ""
	}
	return formatMajorMinor(match[1], match[2])
}

func parseMacOSAgentVersion(userAgent string) string {
	match := reMacOSXVer.FindStringSubmatch(userAgent)
	if match == nil {
		return ""
	}
	if match[1] == "10" && match[2] == "15" {
		return ""
	}
	return formatMajorMinor(match[1], match[2])
}

func parseWindowsAgentVersion(userAgent string) string {
	match := reWindowsNT.FindStringSubmatch(userAgent)
	if match == nil {
		return ""
	}
	switch match[1] + "." + match[2] {
	case "6.3":
		return "8.1"
	case "6.2":
		return "8"
	case "6.1":
		return "7"
	default:
		return ""
	}
}
