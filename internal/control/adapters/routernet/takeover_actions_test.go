//go:build linux || darwin

package routernet

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// labPlan 描述隔离内核实验拓扑，与生产 Spec 无关：
// validate 要求 LAN 为私网地址，而实验用 198.18.0.0/16（基准测试保留段，
// 且 bypassNets 显式排除 198.18.0.0/15 以免 drop fake-ip），
// 因此这里直接构造 plan，交给真实的 actions() 生成规则。
func labPlan() plan {
	return plan{
		iface: "veth-r", ip: "198.18.0.1", bits: 16, cidr: "198.18.0.0/16",
		redir: 23457, tproxy: 23458, dns: 23453,
	}
}

// TestTakeoverActionsParity 保证隔离内核接管验证下发的规则来自真实适配器代码。
// 设置 RP_RULE_DUMP 时把 actions() 的 argv 逐行写出，
// 供 scripts/dev/verify-takeover.sh 在特权容器内直接执行，杜绝手工抄规则。
func TestTakeoverActionsParity(t *testing.T) {
	acts := actions(labPlan())
	lines := make([]string, 0, len(acts))
	for _, a := range acts {
		if len(a.argv) == 0 {
			t.Fatalf("action %q 无 argv", a.step)
		}
		for _, arg := range a.argv {
			if strings.ContainsAny(arg, " \t\r\n'\"\\;`$&|<>(){}[]!*?") {
				t.Fatalf("action %q 含不安全 argv token %q", a.step, arg)
			}
		}
		lines = append(lines, strings.Join(a.argv, " "))
	}
	want := []string{
		"ipset create routepanel_bypass hash:net family inet comment",
		"ipset add routepanel_bypass 0.0.0.0/8 comment routepanel -exist",
		"ipset add routepanel_bypass 10.0.0.0/8 comment routepanel -exist",
		"ipset add routepanel_bypass 100.64.0.0/10 comment routepanel -exist",
		"ipset add routepanel_bypass 127.0.0.0/8 comment routepanel -exist",
		"ipset add routepanel_bypass 169.254.0.0/16 comment routepanel -exist",
		"ipset add routepanel_bypass 172.16.0.0/12 comment routepanel -exist",
		"ipset add routepanel_bypass 192.0.0.0/24 comment routepanel -exist",
		"ipset add routepanel_bypass 192.0.2.0/24 comment routepanel -exist",
		"ipset add routepanel_bypass 192.168.0.0/16 comment routepanel -exist",
		"ipset add routepanel_bypass 198.51.100.0/24 comment routepanel -exist",
		"ipset add routepanel_bypass 203.0.113.0/24 comment routepanel -exist",
		"ipset add routepanel_bypass 224.0.0.0/4 comment routepanel -exist",
		"ipset add routepanel_bypass 240.0.0.0/4 comment routepanel -exist",
		"ipset add routepanel_bypass 255.255.255.255/32 comment routepanel -exist",
		"ipset add routepanel_bypass 198.18.0.0/16 comment routepanel -exist",
		"iptables -w -t nat -N routepanel_nat",
		"iptables -w -t nat -A routepanel_nat -p udp --dport 53 -m comment --comment routepanel -j DNAT --to-destination 198.18.0.1:23453",
		"iptables -w -t nat -A routepanel_nat -p tcp --dport 53 -m comment --comment routepanel -j DNAT --to-destination 198.18.0.1:23453",
		"iptables -w -t nat -A routepanel_nat -p tcp -m set --match-set routepanel_bypass dst -m comment --comment routepanel -j RETURN",
		"iptables -w -t nat -A routepanel_nat -p tcp -m comment --comment routepanel -j REDIRECT --to-ports 23457",
		"iptables -w -t mangle -N routepanel_mangle",
		"iptables -w -t mangle -A routepanel_mangle -m set --match-set routepanel_bypass dst -m comment --comment routepanel -j RETURN",
		"iptables -w -t mangle -A routepanel_mangle -p udp --dport 53 -m comment --comment routepanel -j RETURN",
		"iptables -w -t mangle -A routepanel_mangle -p udp -m comment --comment routepanel -j TPROXY --on-port 23458 --tproxy-mark 0x1/0x1",
		"ip route add local 0.0.0.0/0 dev lo table 159",
		"ip rule add fwmark 0x1/0x1 lookup 159 priority 15900",
		"iptables -w -t nat -A PREROUTING -i veth-r -m comment --comment routepanel -j routepanel_nat",
		"iptables -w -t mangle -A PREROUTING -i veth-r -m comment --comment routepanel -j routepanel_mangle",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("actions() 与隔离验证规则集不一致\ngot:\n%s\nwant:\n%s",
			strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if p := os.Getenv("RP_RULE_DUMP"); p != "" {
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
