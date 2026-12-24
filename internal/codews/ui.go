package codews

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed assets/serve.html
var servePage string

//go:embed assets/toc.css
var tocCSS string

//go:embed assets/toc.js
var tocJS string

const (
	rootSentinel   = "__CW_ROOT_NAME__"
	tocCSSSentinel = "/*__CW_TOC_CSS__*/"
	tocJSSentinel  = "/*__CW_TOC_JS__*/"
)

// RenderPage 装配单页 HTML：注入目录名以及拆分后的目录样式与脚本，避免与工作区文件路径冲突。
func RenderPage(rootName string) string {
	js := jsonString(rootName)
	page := strings.Replace(servePage, `rootName: "`+rootSentinel+`"`, "rootName: "+js, 1)
	page = strings.ReplaceAll(page, rootSentinel, htmlEscape(rootName))
	page = strings.Replace(page, tocCSSSentinel, tocCSS, 1)
	page = strings.Replace(page, tocJSSentinel, tocJS, 1)
	return page
}

func htmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return r.Replace(s)
}

func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(buf.String(), "\n")
}

func encodeJSON(dst *bytes.Buffer, v any) {
	enc := json.NewEncoder(dst)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
