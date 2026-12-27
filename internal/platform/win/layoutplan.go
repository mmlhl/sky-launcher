// @summary 纯几何窗口布局规划：全数量自适应等分平铺、主副导播台、整齐阶梯层叠与全屏模式
package win

import (
	"fmt"
	"math"
	"strings"
)

// WorkArea 描述主屏工作区（物理像素，已排除任务栏区域）。
type WorkArea struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// WindowRect 描述窗口在屏幕坐标系中的可见外框矩形（物理像素）。
type WindowRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// LayoutPlanDetail 描述完整窗口布局规划结果（含实际生效模式、可行性说明与目标矩形）。
type LayoutPlanDetail struct {
	WorkArea      WorkArea     `json:"work_area"`
	Mode          string       `json:"mode"`
	RequestedMode string       `json:"requested_mode"`
	Feasible      bool         `json:"feasible"`
	Reason        string       `json:"reason,omitempty"`
	Cols          int          `json:"cols,omitempty"`
	Rows          int          `json:"rows,omitempty"`
	WindowW       int          `json:"window_w,omitempty"`
	WindowH       int          `json:"window_h,omitempty"`
	SmallWindow   bool         `json:"small_window"`
	Rects         []WindowRect `json:"rects"`
}

// canonicalLayoutMode 将模式名称归一化为 tile（等分平铺）、focus（主副排列）、cascade（阶梯层叠）、fullscreen（全屏叠放）。
func canonicalLayoutMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "fullscreen":
		return "fullscreen"
	case "focus", "master", "auto", "lshape":
		return "focus"
	case "cascade", "cascade:cols", "cascade:rows", "cascade:dual", "cascade:fan":
		return "cascade"
	case "tile", "grid", "":
		return "tile"
	default:
		if strings.HasPrefix(mode, "cascade:") {
			return "cascade"
		}
		return "tile"
	}
}

// normalizeLayoutFloor 统一窗口最小尺寸下限：未启用突破小窗时严格锁定引擎 1024×720 下限。
func normalizeLayoutFloor(smallWin bool, minW, minH int) (int, int) {
	if !smallWin {
		return EngineMinW, EngineMinH
	}
	if minW <= 0 {
		minW = DefaultSmallFloorW
	}
	if minH <= 0 {
		minH = DefaultSmallFloorH
	}
	if minW < HardSmallFloorW {
		minW = HardSmallFloorW
	}
	if minH < HardSmallFloorH {
		minH = HardSmallFloorH
	}
	if minW > EngineMinW {
		minW = EngineMinW
	}
	if minH > EngineMinH {
		minH = EngineMinH
	}
	return minW, minH
}

// resolveUniformGrid 为等分平铺按窗口数量自动分配行列数（1→1×1, 2→2×1, 3-4→2×2, 5-6→3×2, 7-9→3×3, 10-12→4×3, 13-16→4×4）。
func resolveUniformGrid(n, maxCols, maxRows, reqCols, reqRows int) (int, int) {
	if n <= 1 {
		return 1, 1
	}
	maxCols = max(1, maxCols)
	maxRows = max(1, maxRows)

	if reqCols > 0 && reqRows > 0 {
		cols := max(1, min(reqCols, maxCols))
		rows := max(1, min(reqRows, maxRows))
		for cols*rows < n && (cols < maxCols || rows < maxRows) {
			if cols < maxCols && (cols <= rows || rows >= maxRows) {
				cols++
			} else if rows < maxRows {
				rows++
			} else {
				cols++
			}
		}
		return cols, rows
	}
	if reqCols > 0 {
		cols := max(1, min(reqCols, maxCols))
		rows := (n + cols - 1) / cols
		if rows > maxRows {
			rows = maxRows
			cols = min(maxCols, (n+rows-1)/rows)
		}
		return max(1, cols), max(1, rows)
	}
	if reqRows > 0 {
		rows := max(1, min(reqRows, maxRows))
		cols := (n + rows - 1) / rows
		if cols > maxCols {
			cols = maxCols
			rows = min(maxRows, (n+cols-1)/cols)
		}
		return max(1, cols), max(1, rows)
	}

	cols := int(math.Ceil(math.Sqrt(float64(n))))
	if cols > maxCols {
		cols = maxCols
	}
	if cols < 1 {
		cols = 1
	}
	rows := (n + cols - 1) / cols
	if rows > maxRows {
		rows = maxRows
		cols = min(maxCols, (n+rows-1)/rows)
	}
	return max(1, cols), max(1, rows)
}

// planTileRects 生成所有窗口同等大小、整齐铺满工作区的网格矩形（末行空位保持左对齐不拉伸）。
func planTileRects(count int, wa WorkArea, maxCols, maxRows, reqCols, reqRows, minW, minH int) (rects []WindowRect, cols, rows, winW, winH int) {
	cols, rows = resolveUniformGrid(count, maxCols, maxRows, reqCols, reqRows)
	slotW := max(1, wa.W/cols)
	slotH := max(1, wa.H/rows)

	winW, winH = slotW, slotH
	// 仅防止 2×1 等单行多列被拉成瘦高竖屏（高宽比 > 0.78 时按 16:10 封顶并垂直居中）；其余 2×2 / 3×2 / 3×3 / 4×3 等全屏严丝合缝铺满。
	if winH*100 > winW*78 && rows == 1 && cols >= 2 {
		capped := max(minH, winW*10/16)
		if capped < winH {
			winH = capped
		}
	}
	winW = max(minW, min(winW, slotW))
	winH = max(minH, min(winH, slotH))

	offsetX := wa.X + (wa.W-cols*winW)/2
	offsetY := wa.Y + (wa.H-rows*winH)/2
	rects = make([]WindowRect, 0, count)
	for i := 0; i < count; i++ {
		c, r := i%cols, i/cols
		rects = append(rects, WindowRect{
			X: offsetX + c*winW,
			Y: offsetY + r*winH,
			W: winW,
			H: winH,
		})
	}
	return rects, cols, rows, winW, winH
}

// planFocusRects 生成主副排列（1 个大主窗 + N-1 个副窗，覆盖 1..16+ 全部数量），若受最小尺寸限制无法排开返回 false。
func planFocusRects(count int, wa WorkArea, minW, minH int) ([]WindowRect, int, int, bool) {
	if count <= 1 {
		return []WindowRect{{X: wa.X, Y: wa.Y, W: wa.W, H: wa.H}}, wa.W, wa.H, true
	}

	// N = 2：左主 62% + 右副 38%，高度按主窗 16:10 封顶防止竖窗，顶底齐平垂直居中。
	if count == 2 {
		mainW := wa.W * 62 / 100
		auxW := wa.W - mainW
		if mainW < minW || auxW < minW {
			return nil, 0, 0, false
		}
		h := min(wa.H, max(minH, mainW*10/16))
		if h < minH {
			return nil, 0, 0, false
		}
		y := wa.Y + (wa.H-h)/2
		return []WindowRect{
			{X: wa.X, Y: y, W: mainW, H: h},
			{X: wa.X + mainW, Y: y, W: auxW, H: h},
		}, mainW, h, true
	}

	// N = 3 或 4：左主 + 右侧竖排 2/3 个副窗，严丝合缝铺满工作区。
	if count == 3 || count == 4 {
		auxN := count - 1
		mainPct := 62
		if count == 4 {
			mainPct = 66
		}
		mainW := wa.W * mainPct / 100
		auxW := wa.W - mainW
		auxH := wa.H / auxN
		if mainW < minW || auxW < minW || auxH < minH || wa.H < minH {
			return nil, 0, 0, false
		}
		rects := make([]WindowRect, 0, count)
		rects = append(rects, WindowRect{X: wa.X, Y: wa.Y, W: mainW, H: wa.H})
		for i := 0; i < auxN; i++ {
			y := wa.Y + i*auxH
			h := auxH
			if i == auxN-1 {
				h = wa.Y + wa.H - y
			}
			rects = append(rects, WindowRect{X: wa.X + mainW, Y: y, W: auxW, H: h})
		}
		return rects, mainW, wa.H, true
	}

	// N = 5：顶排 4 个副窗（接近 16:9）+ 下方大主窗铺满或居中 16:9。
	if count == 5 {
		topW := wa.W / 4
		topH := max(minH, min(wa.H*35/100, topW*9/16))
		mainH := wa.H - topH
		if topW < minW || topH < minH || mainH < minH || wa.W < minW {
			return nil, 0, 0, false
		}
		mainW := min(wa.W, max(minW, mainH*16/9))
		mainX := wa.X + (wa.W-mainW)/2
		rects := make([]WindowRect, 0, 5)
		rects = append(rects, WindowRect{X: mainX, Y: wa.Y + topH, W: mainW, H: mainH})
		for i := 0; i < 4; i++ {
			x := wa.X + i*topW
			w := topW
			if i == 3 {
				w = wa.X + wa.W - x
			}
			rects = append(rects, WindowRect{X: x, Y: wa.Y, W: w, H: topH})
		}
		return rects, mainW, mainH, true
	}

	// N >= 6：L 形导播台（顶排 k 个 + 右侧 m 个 + 左下大主窗），遍历 (k, m) 寻找全员最接近 16:9 的铺满解。
	auxTotal := count - 1
	bestScore := math.Inf(-1)
	var bestRects []WindowRect
	bestMainW, bestMainH := 0, 0

	for topK := 2; topK <= auxTotal-1; topK++ {
		rightM := auxTotal - topK
		topW := wa.W / topK
		topH := min(wa.H*42/100, topW*9/16)
		if topH < minH {
			topH = minH
		}
		midH := wa.H - topH
		if midH < minH || topW < minW {
			continue
		}
		rightH := midH / rightM
		rightW := min(wa.W*42/100, rightH*16/9)
		if rightW < minW {
			rightW = minW
		}
		mainW := wa.W - rightW
		if rightH < minH || mainW < minW {
			continue
		}

		// 评分：同时兼顾主窗面积、最小副窗面积与各窗贴近 16:9 的比例美观度。
		const target = 16.0 / 9.0
		aTop := float64(topW) / float64(topH)
		aRight := float64(rightW) / float64(rightH)
		aMain := float64(mainW) / float64(midH)
		cost := math.Pow(math.Log(aTop/target), 2)*float64(topK) +
			math.Pow(math.Log(aRight/target), 2)*float64(rightM) +
			math.Pow(math.Log(aMain/target), 2)*2.0
		minSmallArea := math.Min(float64(topW*topH), float64(rightW*rightH))
		score := math.Sqrt(minSmallArea*float64(mainW*midH)) * math.Exp(-cost*0.5)
		if score <= bestScore {
			continue
		}
		bestScore = score
		bestMainW, bestMainH = mainW, midH
		rects := make([]WindowRect, 0, count)
		rects = append(rects, WindowRect{X: wa.X, Y: wa.Y + topH, W: mainW, H: midH})
		for i := 0; i < topK; i++ {
			x := wa.X + i*topW
			w := topW
			if i == topK-1 {
				w = wa.X + wa.W - x
			}
			rects = append(rects, WindowRect{X: x, Y: wa.Y, W: w, H: topH})
		}
		for j := 0; j < rightM; j++ {
			y := wa.Y + topH + j*rightH
			h := rightH
			if j == rightM-1 {
				h = wa.Y + wa.H - y
			}
			rects = append(rects, WindowRect{X: wa.X + mainW, Y: y, W: rightW, H: h})
		}
		bestRects = rects
	}

	if len(bestRects) != count {
		return nil, 0, 0, false
	}
	return bestRects, bestMainW, bestMainH, true
}

// planCascadeRects 生成居中对称的经典对角阶梯层叠，消除“四角分散”与中间黑沟，且每个窗口标题栏完整可见。
func planCascadeRects(count int, wa WorkArea, smallWin bool, minW, minH int) ([]WindowRect, int, int) {
	// 挑选合适的单窗尺寸：既足够大方便操作，又为所有窗口留出阶梯步长。
	w := min(wa.W, max(minW, wa.W*60/100))
	h := min(wa.H, max(minH, w*9/16))
	if count >= 5 {
		w = min(wa.W, max(minW, wa.W*52/100))
		h = min(wa.H, max(minH, w*9/16))
	}
	if !smallWin {
		w = max(w, EngineMinW)
		h = max(h, EngineMinH)
	}
	w = min(w, wa.W)
	h = min(h, wa.H)

	if count == 1 {
		return []WindowRect{{X: wa.X + (wa.W-w)/2, Y: wa.Y + (wa.H-h)/2, W: w, H: h}}, w, h
	}

	spanX := max(0, wa.W-w)
	spanY := max(0, wa.H-h)
	stepX := 48
	stepY := 44
	if maxStepX := spanX / (count - 1); maxStepX < stepX {
		stepX = max(1, maxStepX)
	}
	if maxStepY := spanY / (count - 1); maxStepY < stepY {
		stepY = max(1, maxStepY)
	}
	// 当屏幕富余大且窗口较多（>=5）时适度拉宽水平步长，让每个窗口多露出一点画面。
	if count >= 5 && spanX/(count-1) > stepX {
		stepX = min(72, spanX/(count-1))
	}

	totalW := w + stepX*(count-1)
	totalH := h + stepY*(count-1)
	x0 := wa.X + max(0, (wa.W-totalW)/2)
	y0 := wa.Y + max(0, (wa.H-totalH)/2)

	rects := make([]WindowRect, 0, count)
	for i := 0; i < count; i++ {
		rects = append(rects, WindowRect{
			X: x0 + i*stepX,
			Y: y0 + i*stepY,
			W: w,
			H: h,
		})
	}
	return rects, w, h
}

// PlanLayout 是纯几何规划：仅根据工作区、模式与小窗口下限返回目标矩形序列。
func PlanLayout(mode string, count int, wa WorkArea, cols, rows int, smallWin bool, minW, minH int) []WindowRect {
	return PlanLayoutWithDetail(mode, count, wa, cols, rows, smallWin, minW, minH).Rects
}

// PlanLayoutWithDetail 返回包含生效模式、可行性说明与全部目标矩形的完整规划结果。
func PlanLayoutWithDetail(mode string, count int, wa WorkArea, cols, rows int, smallWin bool, minW, minH int) LayoutPlanDetail {
	requested := canonicalLayoutMode(mode)
	detail := LayoutPlanDetail{
		WorkArea:      wa,
		RequestedMode: requested,
		Mode:          requested,
		Feasible:      true,
		SmallWindow:   smallWin,
		Rects:         []WindowRect{},
	}
	if count <= 0 || wa.W <= 0 || wa.H <= 0 {
		detail.Feasible = false
		return detail
	}
	if count > 256 {
		count = 256
	}
	minW, minH = normalizeLayoutFloor(smallWin, minW, minH)

	if requested == "fullscreen" {
		detail.WindowW = wa.W
		detail.WindowH = wa.H
		return detail
	}

	tileMaxCols := wa.W / minW
	tileMaxRows := wa.H / minH
	tileCap := tileMaxCols * tileMaxRows

	switch requested {
	case "tile":
		if tileCap > 0 && count <= tileCap {
			rects, c, r, ww, wh := planTileRects(count, wa, tileMaxCols, tileMaxRows, cols, rows, minW, minH)
			detail.Cols = c
			detail.Rows = r
			detail.WindowW = ww
			detail.WindowH = wh
			detail.Rects = rects
			return detail
		}
		detail.Feasible = false
		detail.Mode = "cascade"
		if !smallWin {
			detail.Reason = fmt.Sprintf("未开启突破小窗时，当前屏幕（%d×%d）最多并排 %d 个 %d×%d 窗口，已自动转为阶梯层叠（开启「突破小窗」可等分铺满）",
				wa.W, wa.H, tileCap, minW, minH)
		} else {
			detail.Reason = fmt.Sprintf("当前最小尺寸（%d×%d）下屏幕最多并排 %d 个窗口，已自动转为阶梯层叠（可在设置中调小最小宽高）",
				minW, minH, tileCap)
		}
		rects, ww, wh := planCascadeRects(count, wa, smallWin, minW, minH)
		detail.WindowW = ww
		detail.WindowH = wh
		detail.Rects = rects
		return detail

	case "focus":
		if rects, mw, mh, ok := planFocusRects(count, wa, minW, minH); ok {
			detail.WindowW = mw
			detail.WindowH = mh
			detail.Rects = rects
			return detail
		}
		detail.Feasible = false
		detail.Mode = "cascade"
		if !smallWin {
			detail.Reason = fmt.Sprintf("未开启突破小窗时副窗无法小于 %d×%d，已自动转为阶梯层叠（开启「突破小窗」可使用主副排列）", minW, minH)
		} else {
			detail.Reason = "当前屏幕与最小尺寸下无法排开主副布局，已自动转为阶梯层叠"
		}
		rects, ww, wh := planCascadeRects(count, wa, smallWin, minW, minH)
		detail.WindowW = ww
		detail.WindowH = wh
		detail.Rects = rects
		return detail

	default: // cascade
		rects, ww, wh := planCascadeRects(count, wa, smallWin, minW, minH)
		detail.WindowW = ww
		detail.WindowH = wh
		detail.Rects = rects
		return detail
	}
}
