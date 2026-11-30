package server

import (
	"net/url"
	"slices"
	"strings"

	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

const (
	maxPath = 300
	maxUTM  = 120

	channelDirect     = "direct"
	channelSearch     = "search"
	channelSocial     = "social"
	channelVideo      = "video"
	channelAI         = "ai"
	channelEmail      = "email"
	channelReferral   = "referral"
	channelCampaign   = "campaign"
	channelPaid       = "paid"
	channelPaidSearch = "paid search"
	channelPaidSocial = "paid social"
)

// hosts says what kind of place a referrer is, by its registrable part or a label in it.
var hosts = map[string]string{
	"google": channelSearch, "bing.com": channelSearch, "duckduckgo.com": channelSearch, "yandex": channelSearch,
	"ecosia.org": channelSearch, "search.brave.com": channelSearch, "kagi.com": channelSearch,
	"baidu.com": channelSearch, "qwant.com": channelSearch, "startpage.com": channelSearch, "naver.com": channelSearch,
	"yahoo": channelSearch, "seznam.cz": channelSearch,

	"youtube.com": channelVideo, "youtu.be": channelVideo, "vimeo.com": channelVideo, "twitch.tv": channelVideo,

	"chatgpt.com": channelAI, "openai.com": channelAI, "claude.ai": channelAI, "perplexity.ai": channelAI,
	"gemini.google.com": channelAI, "copilot.microsoft.com": channelAI, "grok.com": channelAI, "you.com": channelAI,
	"chat.mistral.ai": channelAI, "chat.deepseek.com": channelAI,

	"facebook.com": channelSocial, "instagram.com": channelSocial, "threads.com": channelSocial,
	"threads.net": channelSocial, "x.com": channelSocial, "t.co": channelSocial, "twitter.com": channelSocial,
	"reddit.com": channelSocial, "linkedin.com": channelSocial, "lnkd.in": channelSocial,
	"tiktok.com": channelSocial, "pinterest.com": channelSocial, "bsky.app": channelSocial,
	"mastodon.social": channelSocial, "news.ycombinator.com": channelSocial, "t.me": channelSocial,
	"telegram.org": channelSocial, "vk.com": channelSocial, "discord.com": channelSocial, "quora.com": channelSocial,
	"producthunt.com": channelSocial, "lobste.rs": channelSocial, "whatsapp.com": channelSocial,

	"mail.google.com": channelEmail, "outlook.live.com": channelEmail, "mail.yahoo.com": channelEmail,
	"mail.proton.me": channelEmail,
}

// detours are places people pass through on the way back to the site, not places they come from.
var detours = []string{"accounts.google.com", "appleid.apple.com", "checkout.stripe.com", "billing.stripe.com"}

func hostChannel(host string) string {
	// The most specific name wins: mail.google.com is not a search.
	for name := host; name != ""; {
		if channel, ok := hosts[name]; ok {
			return channel
		}
		_, rest, found := strings.Cut(name, ".")
		if !found {
			break
		}
		name = rest
	}
	// Some search engines have a domain per country, as google.co.uk.
	for label := range strings.SplitSeq(host, ".") {
		if channel, ok := hosts[label]; ok {
			return channel
		}
	}
	return channelReferral
}

// visit reads a page's path and how it was reached; a nil touch means it was reached from the same site.
func visit(page *url.URL, referrer string) (string, *warehouse.Touch) {
	path := cut(page.EscapedPath(), maxPath)
	if path == "" {
		path = "/"
	}
	query := page.Query()
	touch := &warehouse.Touch{
		Source: cut(query.Get("utm_source"), maxUTM), Medium: cut(query.Get("utm_medium"), maxUTM),
		Campaign: cut(query.Get("utm_campaign"), maxUTM), Term: cut(query.Get("utm_term"), maxUTM),
		Content: cut(query.Get("utm_content"), maxUTM),
	}
	if touch.Source == "" {
		touch.Source = cut(query.Get("ref"), maxUTM)
	}
	from := referrerHost(referrer)
	internal := from != "" && (sameSite(from, bareHost(page)) || isDetour(from))
	if !internal {
		touch.Referrer = from
	}
	click := clickChannel(query)
	if internal && touch.Source == "" && click == "" {
		return path, nil
	}
	touch.Channel = channel(touch, click)
	return path, touch
}

func referrerHost(referrer string) string {
	if referrer == "" {
		return ""
	}
	// An Android app is a referrer too, as android-app://com.google.android.gm.
	parsed, err := url.Parse(referrer)
	if err != nil {
		return ""
	}
	if parsed.Scheme == "android-app" {
		return cut(parsed.Host, maxUTM)
	}
	return cut(bareHost(parsed), maxUTM)
}

func bareHost(from *url.URL) string {
	return strings.TrimPrefix(strings.ToLower(from.Hostname()), "www.")
}

func sameSite(host, site string) bool {
	return host == site || strings.HasSuffix(host, "."+site) || strings.HasSuffix(site, "."+host)
}

func isDetour(host string) bool {
	for _, detour := range detours {
		if sameSite(host, detour) {
			return true
		}
	}
	return false
}

func clickChannel(query url.Values) string {
	if slices.ContainsFunc([]string{"gclid", "gbraid", "wbraid", "msclkid", "yclid"}, query.Has) {
		return channelPaidSearch
	}
	if slices.ContainsFunc([]string{"ttclid", "twclid", "li_fat_id", "rdt_cid"}, query.Has) {
		return channelPaidSocial
	}
	return ""
}

func channel(touch *warehouse.Touch, click string) string {
	if click != "" {
		return click
	}
	place := sourceChannel(touch)
	switch strings.ToLower(touch.Medium) {
	case "cpc", "ppc", "paid", "paidsearch", "paid_search", "paid-social", "paid_social", "display", "banner", "cpm":
		return paid(place)
	case "email", "e-mail", "newsletter":
		return channelEmail
	case "social":
		return channelSocial
	case "video":
		return channelVideo
	}
	if place != "" {
		return place
	}
	if touch.Source != "" || touch.Campaign != "" {
		return channelCampaign
	}
	return channelDirect
}

func paid(place string) string {
	switch place {
	case channelSearch:
		return channelPaidSearch
	case channelSocial, channelVideo:
		return channelPaidSocial
	default:
		return channelPaid
	}
}

// sourceChannel is the kind of place the link's own label or the referrer names.
func sourceChannel(touch *warehouse.Touch) string {
	if touch.Source != "" {
		source := strings.ToLower(touch.Source)
		for _, name := range []string{source, source + ".com"} {
			if found := hostChannel(name); found != channelReferral {
				return found
			}
		}
	}
	if touch.Referrer != "" {
		return hostChannel(touch.Referrer)
	}
	return ""
}

// cut shortens text without splitting a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}
