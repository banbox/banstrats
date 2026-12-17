package adv

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
)

// chartTplInject 是HTML模板里被替换为图表JSON的占位符。
const chartTplInject = "{'inject': 1}"

// chartData 是写入chart.js模板的图表数据（本地实现，替代引擎内已移除的opt.Chart）。
type chartData struct {
	TplData   []byte     `json:"-"`
	Precision float64    `json:"-"` // 有效数字个数，0表示不处理
	Title     string     `json:"title"`
	Labels    []string   `json:"labels"`
	Datasets  []*chartDs `json:"datasets"`
}

type chartDs struct {
	Label           string    `json:"label"`
	Data            []float64 `json:"data"`
	Color           string    `json:"color,omitempty"`
	BorderColor     string    `json:"borderColor,omitempty"`
	BackgroundColor string    `json:"backgroundColor,omitempty"`
	YAxisID         string    `json:"yAxisID,omitempty"`
	Hidden          bool      `json:"hidden"`
}

// dump 渲染图表HTML；NaN/Inf被跳过，并用后一个有效值填补空缺。
func (g *chartData) dump(tpl []byte) ([]byte, error) {
	for _, it := range g.Datasets {
		col := make([]float64, 0, len(it.Data))
		prevID := 0
		for i, v := range it.Data {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			} else if prevID+1 < i {
				for j := prevID + 1; j < i; j++ {
					col = append(col, v)
				}
			}
			prevID = i
			if g.Precision > 0 {
				v = roundSignif(v, int(g.Precision))
			}
			col = append(col, v)
		}
		it.Data = col
	}
	if len(g.TplData) > 0 {
		tpl = g.TplData
	}
	data, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	return []byte(strings.Replace(string(tpl), chartTplInject, string(data), 1)), nil
}

func (g *chartData) dumpFile(path string, tpl []byte) error {
	data, err := g.dump(tpl)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// roundSignif 四舍五入到n位有效数字。
func roundSignif(v float64, n int) float64 {
	if v == 0 || n <= 0 {
		return v
	}
	out, err := strconv.ParseFloat(strconv.FormatFloat(v, 'e', n-1, 64), 64)
	if err != nil {
		return v
	}
	return out
}
