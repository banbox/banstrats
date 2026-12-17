package adv

import (
	"archive/zip"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/banbox/banbot/biz/dataio"
	"github.com/banbox/banbot/cli/cmdkit"
	"github.com/banbox/banbot/entry"
	"github.com/banbox/banexg"
	"github.com/banbox/banexg/errs"
)

const csvDateFmt = "2006-01-02 15:04:05"

// parseTimeRange 解析"YYYYMMDD-YYYYMMDD"（或用".."分隔）为UTC毫秒时间戳。
func parseTimeRange(timeRange string) (int64, int64, error) {
	sep := "-"
	if strings.Contains(timeRange, "..") {
		sep = ".."
	}
	parts := strings.Split(timeRange, sep)
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid time range format: %s", timeRange)
	}
	var res [2]int64
	for i, p := range parts {
		t, err := time.ParseInLocation("20060102", strings.TrimSpace(p), time.UTC)
		if err != nil {
			return 0, 0, err
		}
		res[i] = t.UnixMilli()
	}
	return res[0], res[1], nil
}

// tfMillis 把"5m"/"1h"/"1d"这类周期转为毫秒数。
func tfMillis(tf string) (int64, error) {
	if len(tf) < 2 {
		return 0, fmt.Errorf("invalid timeframe: %q", tf)
	}
	num, err := strconv.Atoi(tf[:len(tf)-1])
	if err != nil || num <= 0 {
		return 0, fmt.Errorf("invalid timeframe: %q", tf)
	}
	var unit time.Duration
	switch tf[len(tf)-1] {
	case 's':
		unit = time.Second
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	case 'd':
		unit = 24 * time.Hour
	case 'w':
		unit = 7 * 24 * time.Hour
	case 'M':
		unit = 30 * 24 * time.Hour
	case 'y':
		unit = 365 * 24 * time.Hour
	default:
		return 0, fmt.Errorf("invalid timeframe: %q", tf)
	}
	return int64(num) * int64(unit/time.Millisecond), nil
}

// getKline 读取数据库中已有的K线（经`kline export`同一入口导出到临时目录后读回）。
// 引擎不再向策略包暴露带自动下载的取数函数：缺数据时先用`bot kline down`下载。
func getKline(common *cmdkit.Common, market, symbol, tf, timeRange string) ([]*banexg.Kline, error) {
	startMS, endMS, err := parseTimeRange(timeRange)
	if err != nil {
		return nil, fmt.Errorf("invalid chart time range %q: %w", timeRange, err)
	}
	outDir, err := os.MkdirTemp("", "banstrats-adv-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(outDir)

	proc := common.Process()
	proc.Load.TimeRange = timeRange
	proc.Load.Pairs = []string{symbol}
	proc.Load.TimeFrames = []string{tf}
	proc.Load.TimeZone = "UTC" // 导出的CSV时间按UTC书写，读回时同样按UTC解析
	proc.Log.TimeZone = "UTC"
	if expErr := entry.RunExportKlines(proc, market, dataio.ExportOptions{
		Out: outDir, Pairs: []string{symbol}, TimeFrames: []string{tf}, Adj: "none",
	}); expErr != nil {
		return nil, expErr
	}
	klines, err := readExportedKlines(outDir, symbol, tf)
	if err != nil {
		return nil, err
	}
	res := klines[:0]
	for _, k := range klines {
		if k.Time >= startMS && k.Time < endMS {
			res = append(res, k)
		}
	}
	if len(res) == 0 {
		return nil, errs.NewMsg(errs.CodeRunTime, "no kline data got: download it first with `kline down`")
	}
	return res, nil
}

func readExportedKlines(dir, symbol, tf string) ([]*banexg.Kline, error) {
	clean := strings.ReplaceAll(strings.ReplaceAll(symbol, "/", "_"), ":", "_")
	zipPath := filepath.Join(dir, fmt.Sprintf("%s_%s.zip", clean, tf))
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("kline export produced no data for %s %s: %w", symbol, tf, err)
	}
	defer zr.Close()
	var res []*banexg.Kline
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		rows, err := readKlineRows(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		res = append(res, rows...)
	}
	return res, nil
}

// readKlineRows 解析导出CSV：date,open,high,low,close,volume,buy_volume。
func readKlineRows(r io.Reader) ([]*banexg.Kline, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	var res []*banexg.Kline
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		if len(row) < 6 {
			continue
		}
		t, err := time.ParseInLocation(csvDateFmt, row[0], time.UTC)
		if err != nil {
			continue // 表头
		}
		vals := make([]float64, 6)
		for i := range vals {
			if i+1 < len(row) {
				vals[i], err = strconv.ParseFloat(row[i+1], 64)
				if err != nil {
					return nil, err
				}
			}
		}
		k := &banexg.Kline{Time: t.UnixMilli(), Open: vals[0], High: vals[1], Low: vals[2], Close: vals[3], Volume: vals[4]}
		if len(row) > 6 {
			k.BuyVolume, _ = strconv.ParseFloat(row[6], 64)
		}
		res = append(res, k)
	}
	return res, nil
}

// openBrowser 用系统默认程序打开url。
func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
