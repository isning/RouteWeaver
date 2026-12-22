package httpapi

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func acceptsSubscriptionPage(headers []string, configMediaType string) bool {
	htmlQuality := 0.0
	configQualities := [3]float64{-1, -1, -1}
	configType, _, _ := strings.Cut(configMediaType, "/")
	configWildcard := configType + "/*"
	for _, header := range headers {
		for _, item := range strings.Split(header, ",") {
			media, params, err := mime.ParseMediaType(item)
			if err != nil {
				continue
			}
			quality := 1.0
			if raw, specified := params["q"]; specified {
				quality, err = strconv.ParseFloat(raw, 64)
				if err != nil || !(quality >= 0 && quality <= 1) {
					continue
				}
			}
			switch media {
			case "text/html":
				htmlQuality = max(htmlQuality, quality)
			case configMediaType:
				configQualities[0] = max(configQualities[0], quality)
			case configWildcard:
				configQualities[1] = max(configQualities[1], quality)
			case "*/*":
				configQualities[2] = max(configQualities[2], quality)
			}
		}
	}
	if htmlQuality <= 0 {
		return false
	}
	for _, quality := range configQualities {
		if quality >= 0 {
			return htmlQuality >= quality
		}
	}
	return true
}

//go:embed subscription_page.js
var subscriptionPageScript string

var subscriptionPage = template.Must(template.New("subscription").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{.Title}}</title>
<link rel="alternate" type="application/json" href="{{.InfoURL}}">
<style>
  :root { color-scheme: light dark; font-family: system-ui, sans-serif; line-height: 1.5; }
  body { margin: 0; }
  main { box-sizing: border-box; width: min(100%, 36rem); margin: clamp(1rem, 8vh, 5rem) auto; padding: clamp(1rem, 5vw, 2rem); }
  h1 { margin: 0 0 1.5rem; overflow-wrap: anywhere; font-size: clamp(1.5rem, 5vw, 2rem); }
  .announcement { white-space: pre-wrap; overflow-wrap: anywhere; margin: 0 0 1.5rem; }
  dl { display: grid; gap: .75rem; margin: 0 0 1.5rem; }
  [hidden] { display: none !important; }
  dl div { display: flex; justify-content: space-between; flex-wrap: wrap; gap: .25rem 1rem; }
  dd { margin: 0; font-variant-numeric: tabular-nums; }
  .subscription-format { display: block; max-width: 100%; margin: .5rem 0; font: inherit; padding: .375rem; }
  .subscription-link { display: flex; flex-wrap: wrap; gap: .5rem; margin: .5rem 0 1.5rem; }
  .subscription-link input { flex: 1 1 15rem; min-width: 0; font: inherit; padding: .5rem; }
  .subscription-link button { min-height: 2.75rem; font: inherit; }
  nav { display: flex; align-items: center; flex-wrap: wrap; gap: .5rem 1rem; }
  nav a { display: inline-flex; align-items: center; min-height: 2.75rem; }
  .primary { padding: 0 .875rem; border-radius: .5rem; color: HighlightText; background: Highlight; text-decoration: none; }
  a:focus-visible { outline: 2px solid Highlight; outline-offset: 3px; }
</style>
</head>
<body><main>
<div id="subscription-content">
<h1 id="subscription-title">{{.Title}}</h1>
<p id="subscription-announcement" class="announcement"{{if not .Announcement}} hidden{{end}}>{{.Announcement}}</p>
{{if .FeedURL}}<label for="subscription-link">订阅链接</label>
<select id="subscription-format" class="subscription-format" aria-label="订阅格式" hidden>
<option value="{{.FeedURL}}">默认格式</option>
<option value="{{.ConfigURL}}">{{.ConfigFormat}}</option>
{{range .Alternates}}<option value="{{.URL}}">{{.Format}}</option>{{end}}
{{if .EncodedLinksURL}}<option value="{{.EncodedLinksURL}}">Base64 节点列表</option>{{end}}
{{if .HappURL}}<option value="{{.HappURL}}">Happ</option>{{end}}
</select>
<div class="subscription-link">
<input id="subscription-link" type="text" value="{{.FeedURL}}" readonly spellcheck="false">
<button id="copy-subscription-link" type="button" hidden>复制订阅链接</button>
</div>{{end}}
<dl id="subscription-details"{{if not (or .Usage .Expiry)}} hidden{{end}}>
<div id="subscription-usage"{{if not .Usage}} hidden{{end}}><dt>已用流量</dt><dd>{{.Usage}}{{if .Quota}} / {{.Quota}}{{end}}</dd></div>
<div id="subscription-expiry"{{if not .Expiry}} hidden{{end}}><dt>到期时间</dt><dd><time datetime="{{.Expiry}}">{{.ExpiryLabel}}</time></dd></div>
</dl>
<nav aria-label="订阅操作">
{{if .ConfigURL}}<a class="primary" href="{{.ConfigURL}}">{{.ConfigLabel}}</a>{{end}}
<a{{if not .ConfigURL}} class="primary"{{end}} href="{{.BundleURL}}">下载配置包</a>
{{range .Alternates}}<a href="{{.URL}}">{{.Label}}</a>{{end}}
{{if .LinksURL}}<a href="{{.LinksURL}}">下载分享链接</a>
<a href="{{.EncodedLinksURL}}">下载 Base64 节点列表</a>
<a data-import-client="shadowrocket" data-import-url="{{.FeedURL}}" href="{{.ShadowrocketURL}}">在 Shadowrocket 中导入</a>
<a data-import-client="v2rayng" data-import-url="{{.FeedURL}}" href="{{.V2RayNGURL}}">在 v2rayNG 中导入</a>
<a data-import-client="sing-box" data-import-url="{{.SingBoxProfileURL}}"{{if not .SingBoxURL}} hidden{{end}} href="{{.SingBoxURL}}">在 sing-box 中导入</a>
<a{{if not .HappURL}} hidden{{end}} href="{{.HappURL}}">下载 Happ 订阅</a>{{end}}
<a id="subscription-support"{{if .SupportURL}} href="{{.SupportURL}}"{{else}} hidden{{end}} rel="noreferrer">获取支持</a>
</nav>
</div>
<p id="subscription-status" role="status"></p>
</main><script>{{.Script}}</script></body></html>`))

type subscriptionPageDownload struct{ Label, URL, Format string }

type subscriptionPageView struct {
	subscriptionPageInfo
	Usage, Quota, Expiry, BundleURL, ConfigURL, ConfigLabel, ConfigFormat, InfoURL, LinksURL, EncodedLinksURL, HappURL, FeedURL, SingBoxProfileURL string
	ShadowrocketURL, V2RayNGURL                                                                                                                    template.URL
	SingBoxURL                                                                                                                                     template.URL
	Alternates                                                                                                                                     []subscriptionPageDownload
	Script                                                                                                                                         template.JS
}

type subscriptionPageInfo struct {
	Title        string     `json:"title"`
	Announcement string     `json:"announcement,omitempty"`
	SupportURL   string     `json:"supportURL,omitempty"`
	UsedBytes    *int64     `json:"usedBytes,omitempty"`
	QuotaBytes   *int64     `json:"quotaBytes,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	ExpiryLabel  string     `json:"expiryLabel,omitempty"`
}

func (h *server) newSubscriptionPageInfo(output Output, overview *Overview, delivery subscriptionDeliverySettings) subscriptionPageInfo {
	info := subscriptionPageInfo{Title: delivery.displayTitle(output.Name), SupportURL: delivery.SupportURL, Announcement: delivery.Announcement}
	if info.Title == "" {
		info.Title = "订阅"
	}
	if overview != nil {
		info.UsedBytes = &overview.Usage.WeightedBytes
		if overview.QuotaBytes > 0 {
			info.QuotaBytes = &overview.QuotaBytes
		}
		info.ExpiresAt = overview.Entitlement.ExpiresAt
		if info.ExpiresAt != nil {
			var settings Settings
			_ = h.s.Get("settings", "platform", &settings)
			location, err := service.DisplayLocation(settings.Timezone)
			if err != nil {
				location = service.DefaultLocation
			}
			local := info.ExpiresAt.In(location)
			info.ExpiryLabel = local.Format("2006-01-02 15:04 UTC")
			if _, offset := local.Zone(); offset != 0 {
				info.ExpiryLabel += local.Format("-07:00")
			}
		}
	}
	return info
}

func serveSubscriptionPage(w http.ResponseWriter, output Output, info subscriptionPageInfo, feedURL string, headOnly bool, link func(format string) string) {
	digest := sha256.Sum256([]byte(subscriptionPageScript))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'none'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if headOnly {
		w.WriteHeader(http.StatusOK)
		return
	}
	page := subscriptionPageView{subscriptionPageInfo: info, BundleURL: link("bundle"), InfoURL: link("info"), Script: template.JS(subscriptionPageScript)}
	if len(output.ResourceFiles) == 0 {
		page.FeedURL = feedURL
		page.ConfigURL = link("config")
		page.ConfigLabel, page.ConfigFormat = "下载配置", "原始配置"
		switch output.Target.AdapterID {
		case "mihomo":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("mihomo"), "下载 Mihomo 配置", "Mihomo"
		case "sing-box":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("sing-box"), "下载 sing-box 配置", "sing-box"
		case "surge":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("surge"), "下载 Surge 配置", "Surge"
		case "loon":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("loon"), "下载 Loon 配置", "Loon"
		case "quanx":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("quanx"), "下载 Quantumult X 配置", "Quantumult X"
		case "shadowrocket":
			page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("shadowrocket"), "下载 Shadowrocket 配置", "Shadowrocket"
		case "xray":
			if output.hasXrayConfig() {
				page.ConfigURL, page.ConfigLabel, page.ConfigFormat = link("xray"), "下载 Xray 配置", "Xray"
			}
		}
		if output.Target.AdapterID != "mihomo" && output.MihomoAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Mihomo 配置", link("mihomo"), "Mihomo"})
		}
		if output.Target.AdapterID != "sing-box" && output.SingBoxAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 sing-box 配置", link("sing-box"), "sing-box"})
		}
		if output.Target.AdapterID != "surge" && output.SurgeAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Surge 配置", link("surge"), "Surge"})
		}
		if output.Target.AdapterID != "loon" && output.LoonAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Loon 配置", link("loon"), "Loon"})
		}
		if output.Target.AdapterID != "quanx" && output.QuanXAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Quantumult X 配置", link("quanx"), "Quantumult X"})
		}
		if output.Target.AdapterID != "shadowrocket" && output.ShadowrocketAlternative != "" {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Shadowrocket 配置", link("shadowrocket"), "Shadowrocket"})
		}
		if output.Target.AdapterID != "xray" && output.hasXrayConfig() {
			page.Alternates = append(page.Alternates, subscriptionPageDownload{"下载 Xray 配置", link("xray"), "Xray"})
		}
	}
	if page.ConfigURL != "" && output.Mode == render.NodesOnly && output.ShareLinks != "" {
		page.LinksURL = link("links")
		page.EncodedLinksURL = link("links-base64")
		page.HappURL = link("happ")
		page.ShadowrocketURL = template.URL("shadowrocket://add/sub://" + base64.StdEncoding.EncodeToString([]byte(page.FeedURL)) + "?remark=" + url.QueryEscape(info.Title))
		page.V2RayNGURL = template.URL("v2rayng://install-sub?url=" + url.QueryEscape(page.FeedURL) + "&name=" + url.QueryEscape(info.Title))
		singBoxProfileURL := ""
		if output.Target.AdapterID == "sing-box" {
			singBoxProfileURL = page.FeedURL
		} else if output.SingBoxAlternative != "" {
			singBoxProfileURL = link("sing-box")
		}
		if singBoxProfileURL != "" {
			page.SingBoxProfileURL = singBoxProfileURL
			page.SingBoxURL = template.URL((&url.URL{
				Scheme: "sing-box", Host: "import-remote-profile",
				RawQuery: url.Values{"url": []string{singBoxProfileURL}}.Encode(),
				Fragment: info.Title,
			}).String())
		}
	}
	if info.UsedBytes != nil {
		page.Usage = subscriptionBytes(*info.UsedBytes)
	}
	if info.QuotaBytes != nil {
		page.Quota = subscriptionBytes(*info.QuotaBytes)
	}
	if info.ExpiresAt != nil {
		page.Expiry = info.ExpiresAt.UTC().Format(time.RFC3339)
	}
	var body bytes.Buffer
	if err := subscriptionPage.Execute(&body, page); err != nil {
		fail(w, 500, "cannot render subscription page")
		return
	}
	_, _ = w.Write(body.Bytes())
}

func subscriptionBytes(amount int64) string {
	value := float64(amount)
	for _, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"} {
		if value < 1024 || unit == "PiB" {
			digits := 1
			if unit == "B" {
				digits = 0
			}
			return strconv.FormatFloat(value, 'f', digits, 64) + " " + unit
		}
		value /= 1024
	}
	return ""
}
