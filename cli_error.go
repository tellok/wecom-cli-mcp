package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	commandTooLargeCode = 640463
	commandTooLargeHint = "命令大小超限，请拆分提交"
	maxErrorMessage     = 1024
)

func wecomFailure(output M) M {
	wrapped, hasError := output["error"]
	if detail, ok := wrapped.(M); ok {
		if code, ok := wecomErrorCode(detail["code"]); ok {
			return wecomErrorResult("CLI", code, detail["message"])
		}
	}
	if code, ok := wecomErrorCode(output["errcode"]); ok && code != 0 {
		return wecomErrorResult("API", code, output["errmsg"])
	}
	if hasError {
		return toolResult("WeCom CLI returned an error", true)
	}
	return nil
}

func wecomErrorCode(raw any) (int64, bool) {
	var text string
	switch value := raw.(type) {
	case json.Number:
		text = value.String()
	case string:
		text = value
	default:
		return 0, false
	}
	code, err := strconv.ParseInt(text, 10, 64)
	return code, err == nil
}

func wecomErrorResult(source string, code int64, raw any) M {
	text := fmt.Sprintf("WeCom %s error (code %d)", source, code)
	message, _ := raw.(string)
	message = redactWecomError(message)
	if code == commandTooLargeCode && !strings.Contains(message, commandTooLargeHint) {
		text += "\n" + commandTooLargeHint
	}
	if message != "" {
		text += "\n" + message
	}
	return toolResult(text, true)
}

const errorFieldValue = `(?:"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|\x60[^\x60\r\n]*\x60|\[[^\]\r\n]*\]|[^\s\p{Z}\x60"'<>,;()\[\]{}，。；！？、（）【】]+)`
const absolutePathStart = `(?:[a-z]:[\\/]|~?/)`

var wecomErrorRedactions = []struct {
	pattern *regexp.Regexp
	replace string
}{
	// Some CLI messages include diagnostic bodies or complete HTTP headers.
	{regexp.MustCompile(`(?is)(\b(?:request[ _-]?body|response[ _-]?body|raw[ _-]?response)["']?\s*[:=：]\s*).+`), `$1[redacted]`},
	{regexp.MustCompile(`(?is)(\b(?:body|payload)["']?\s*[:=：]\s*)[\[{<].*`), `$1[redacted]`},
	{regexp.MustCompile(`(?i)(\b(?:authorization|proxy[-_]authorization|cookie|set[-_]cookie)["']?[ \t]*[:=：][ \t]*)[^\r\n]+`), `$1[redacted]`},
	{regexp.MustCompile(`(?i)\bBearer[ \t]+[a-z0-9._~+/=-]+`), `Bearer [redacted]`},
	{regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s\p{Z}<>"'\x60，。；！？、（）【】]+`), `[redacted]`},
	{regexp.MustCompile(`(?i)(\b(?:(?:[a-z0-9_-]+[_-]|access|refresh|session|client|app|corp)?(?:token|secret|password|passwd|passphrase|api[_-]?key)|scode|call[_-]?id|(?:request|trace|doc|page|chat|corp|user|media)[_-]?id|hint|(?:from\s+)?ip)["']?\s*[:=：]\s*)` + errorFieldValue), `$1[redacted]`},
	{regexp.MustCompile(`(?i)\b[ab]1_[a-z0-9_-]{8,}\b`), `[redacted]`},
	{regexp.MustCompile(`(?i)(^|[\s\p{Z}(:=（：])(?:"` + absolutePathStart + `[^"\r\n]+"|'` + absolutePathStart + `[^'\r\n]+'|` + absolutePathStart + `[^\s\p{Z}<>"'\x60,;，。；！？、（）【】]+)`), `$1[redacted]`},
}

func redactWecomError(message string) string {
	for _, rule := range wecomErrorRedactions {
		message = rule.pattern.ReplaceAllString(message, rule.replace)
	}
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > maxErrorMessage {
		const ellipsis = "…"
		end := maxErrorMessage - len(ellipsis)
		for !utf8.RuneStart(message[end]) {
			end--
		}
		message = message[:end] + ellipsis
	}
	return message
}
