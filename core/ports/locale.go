package ports

// SystemLocale keeps platform language detection optional for headless hosts
// and test adapters. A desktop preference belongs to the current window only.
func SystemLocale(host any) string {
	if source, ok := host.(interface{ SystemLocale() string }); ok && source.SystemLocale() == "zh-CN" {
		return "zh-CN"
	}
	return "en-US"
}
