package adv

import (
	_ "embed"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banbot/cli/cmdkit"
	"github.com/banbox/banexg/log"
	"go.uber.org/zap"
)

//go:embed chartLine.html
var chartTpl []byte

func genChartDemo() {
	values := make([]float64, 100)
	labels := make([]string, 100)
	for i := range values {
		values[i] = math.Pow(float64(i), 1.5)
		labels[i] = strconv.Itoa(i)
	}
	g := chartData{
		Labels: labels,
		Datasets: []*chartDs{
			{
				Label:       "pow(x, 1.5)",
				Data:        values,
				BorderColor: "rgb(75, 192, 192)",
			},
		},
	}
	_ = g.dumpFile("D:/dump_pairs2.html", chartTpl)
}

// genAnyChart 生成任意K线图表示例
func genAnyChart(common *cmdkit.Common, market, symbol, tf, timeRange string) error {
	klines, err := getKline(common, market, symbol, tf, timeRange)
	if err != nil {
		return err
	}

	// 准备图表数据
	labels := make([]string, len(klines))
	prices := make([]float64, len(klines))
	for i, k := range klines {
		labels[i] = time.UnixMilli(k.Time).UTC().Format("2006-01-02")
		prices[i] = k.Close
	}

	// 创建数据集
	datasets := []*chartDs{
		{
			Label:       fmt.Sprintf("%s Close Price", symbol),
			Data:        prices,
			BorderColor: "rgb(75, 192, 192)",
		},
	}

	// 生成图表
	title := fmt.Sprintf("%s %s %s Chart", cmpMarket(market), symbol, tf)
	g := &chartData{
		TplData:   chartTpl,
		Title:     title,
		Labels:    labels,
		Datasets:  datasets,
		Precision: 2,
	}

	// 保存并打开文件
	workDir, err := os.Getwd()
	if err != nil {
		return err
	}
	outDir := filepath.Join(workDir, "charts")
	if err = os.MkdirAll(outDir, 0755); err != nil {
		return err
	}

	symbolClean := strings.ReplaceAll(strings.ReplaceAll(symbol, "/", ""), ":", "_")
	outPath := filepath.Join(outDir, fmt.Sprintf("%s_%s_%s.html", cmpMarket(market), symbolClean, tf))
	if err := g.dumpFile(outPath, chartTpl); err != nil {
		return err
	}

	log.Info("chart generated", zap.String("path", outPath))
	_ = openBrowser("file://" + outPath)
	return nil
}

// cmpMarket 返回用于标题和文件名的市场标签；未指定时为"default"。
func cmpMarket(market string) string {
	label := strings.NewReplacer("/", "_", ":", "_", " ", "_").Replace(market)
	if label == "" {
		return "default"
	}
	return label
}
