//go:build linux || darwin

package routernet

import (
	"slices"
	"strings"
	"testing"
)

func TestCanonicalRuleDefaultOnIP(t *testing.T) {
	got := canonicalRule(strings.Fields("-A routepanel_mangle -p udp -m udp --dport 53 -m comment --comment routepanel -j TPROXY --on-port 23468 --on-ip 0.0.0.0 --tproxy-mark 0x1/0x1"))
	want := []string{"-A", "routepanel_mangle", "-p", "udp", "--dport", "53", "-m", "comment", "--comment", "routepanel", "-j", "TPROXY", "--on-port", "23468", "--tproxy-mark", "0x1/0x1"}
	if !slices.Equal(got, want) {
		t.Fatalf("canonicalRule got %q want %q", got, want)
	}
	other := canonicalRule(strings.Fields("-A routepanel_mangle -p udp -j TPROXY --on-port 23468 --on-ip 10.0.0.1 --tproxy-mark 0x1/0x1"))
	if slices.Contains(other, "0.0.0.0") || !slices.Contains(other, "10.0.0.1") {
		t.Fatalf("non-default on-ip was folded: %q", other)
	}
}

func TestLinkOKPeerSuffix(t *testing.T) {
	out := "5: veth-r2@if4: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP\n    link/ether 00:11:22:33:44:55 brd ff:ff:ff:ff:ff:ff\n"
	if !linkOK(out, "veth-r2") {
		t.Fatal("peer-backed veth link should match")
	}
	if linkOK(out, "veth-r") || linkOK(out, "veth-r20") {
		t.Fatal("prefix/suffix lookalike matched")
	}
	if !linkOK("2: br0: <BROADCAST,UP>", "br0") {
		t.Fatal("plain interface should match")
	}
}

func TestClassifySetKernelRevision(t *testing.T) {
	p := mustPlan()
	want := bypassCIDRs(p.cidr)
	body := "Name: routepanel_bypass\nType: hash:net\nRevision: 7\n" +
		"Header: family inet hashsize 1024 maxelem 65536 comment bucketsize 12 initval 0xcc0fb902\n" +
		"Size in memory: 1821\nReferences: 2\nNumber of entries: 15\nMembers:\n"
	for _, cidr := range want {
		member := cidr
		if cidr == "255.255.255.255/32" {
			member = "255.255.255.255"
		}
		body += member + " comment \"routepanel\"\n"
	}
	if own, ok := classifySet(body, want); !ok || own != ownYes {
		t.Fatalf("real kernel set output: own=%v ok=%v", own, ok)
	}
	if own, ok := classifySet(body+"1.2.3.0/24 comment \"routepanel\"\n", want); !ok || own != ownForeign {
		t.Fatalf("extra member not foreign: own=%v ok=%v", own, ok)
	}
	badHeader := "Name: routepanel_bypass\nType: hash:net\nHeader: family inet comment mystery 1\nMembers:\n"
	if own, ok := classifySet(badHeader, want); !ok || own != ownForeign {
		t.Fatalf("unknown header token not foreign: own=%v ok=%v", own, ok)
	}
}
