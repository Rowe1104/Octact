//go:build octact_native && octact_ice_lab

package audit

func init() {
	summaries["ice_observe"] = "回环实验观察映射"
	summaries["ice_exchange"] = "离线实验交换候选"
	summaries["ice_check"] = "离线实验核验提名"
}
