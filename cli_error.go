package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	commandTooLargeCode = 640463
	commandTooLargeHint = "命令大小超限，请拆分提交"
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
	if code == commandTooLargeCode && !strings.Contains(message, commandTooLargeHint) {
		text += "\n" + commandTooLargeHint
	}
	if message != "" {
		text += "\n" + message
	}
	return toolResult(text, true)
}
