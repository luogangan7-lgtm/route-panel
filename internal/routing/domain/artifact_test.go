package domain

import "testing"

func TestRuleFormatMatrix(t *testing.T) {
	for _, format := range []Format{YAML, Text, MRS, "unknown"} {
		for _, kind := range []Behavior{Domain, IPCIDR, Classical, "unknown"} {
			valid := format != "unknown" && kind != "unknown" && !(format == MRS && kind == Classical)
			if format.Supports(kind) != valid {
				t.Errorf("format %q behavior %q want %v", format, kind, valid)
			}
		}
	}
}
