package ipc

import "testing"

func TestInspectCrossStrict(t *testing.T) {
	d := Object{"path": "relay",
		"pair_dial_ms": 0, "pair_tries": 0, "pair_tls_ms": 0, "pair_frame_ms": 0, "pair_reply_ms": 0, "pair_eof_ms": 0, "business_dial_ms": 0, "business_tries": 0, "business_tls_ms": 0, "hello_ms": 0, "stun_requests": 0, "stun_responses": 0, "stun_expired": 0, "punch_controls": 0, "direct_sockets": 0, "punch_writes": 0, "udp_blocked": 0, "shown_ms": 0, "decision_ms": 0,
		"warm_ms": 0, "dns_ms": 2, "load_ms": 0, "start_ms": 0, "ready_ms": 0, "bootstrap_ms": 0, "resolved": 1, "stun_dns": 2, "stun_answers": 1, "nat_known": 0, "candidates": 1, "review_ms": 2, "pair_ms": 4, "handshake_ms": 6, "first_rpc_ms": 5, "merged": 1}
	r := Object{"enabled": false, "listen": nil, "paused": false, "policy_valid": true, "audit_ready": true, "indicator_ready": true, "residual_count": 0, "cross": d}
	if !validResult("inspect", r) {
		t.Fatal("valid diagnostics rejected")
	}
	for key, value := range (Object{"path": "external", "dns_ms": -1, "endpoint": "private", "merged": "text"}) {
		old, exists := d[key]
		d[key] = value
		if validResult("inspect", r) {
			t.Fatal("invalid field accepted", key)
		}
		if exists {
			d[key] = old
		} else {
			delete(d, key)
		}
	}
}

func TestInspectPairFailureStrict(t *testing.T) {
	failure := Object{"phase": "tls", "category": "timeout", "elapsed_ms": 6100, "phase_ms": 5000, "dials": 1, "handshakes": 1, "submitted": false}
	r := Object{"enabled": false, "listen": nil, "paused": false, "policy_valid": true, "audit_ready": true, "indicator_ready": true, "residual_count": 0, "last_pair_failure": failure}
	if !validResult("inspect", r) {
		t.Fatal("diagnostics rejected")
	}
	for k, v := range (Object{"phase": "custom", "category": "details", "dials": 4, "handshakes": 3, "submitted": 0, "elapsed_ms": 20, "phase_ms": -1, "address": "private"}) {
		prev, exists := failure[k]
		failure[k] = v
		if validResult("inspect", r) {
			t.Fatal("unsafe diagnostic", k)
		}
		if exists {
			failure[k] = prev
		} else {
			delete(failure, k)
		}
	}
}
