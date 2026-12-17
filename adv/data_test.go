package adv

import (
	"strings"
	"testing"
)

func TestReadKlineRowsAndHelpers(t *testing.T) {
	rows, err := readKlineRows(strings.NewReader("2024-10-01 00:00:00,1,2,0.5,1.5,10,4\n"))
	if err != nil || len(rows) != 1 || rows[0].Time != 1727740800000 || rows[0].Close != 1.5 || rows[0].BuyVolume != 4 {
		t.Fatalf("rows %+v err %v", rows, err)
	}
	if ms, err := tfMillis("1h"); err != nil || ms != 3600000 {
		t.Fatalf("tfMillis %v %v", ms, err)
	}
	if _, _, err := parseTimeRange("20241001-20250101"); err != nil {
		t.Fatal(err)
	}
}

func TestChartDumpInjectsData(t *testing.T) {
	g := &chartData{Title: "t", Labels: []string{"a", "b"}, Precision: 2,
		Datasets: []*chartDs{{Label: "x", Data: []float64{1.234, 5.678}}}}
	out, err := g.dump(chartTpl)
	if err != nil || strings.Contains(string(out), chartTplInject) || !strings.Contains(string(out), "1.2") {
		t.Fatalf("dump failed: %v", err)
	}
}
