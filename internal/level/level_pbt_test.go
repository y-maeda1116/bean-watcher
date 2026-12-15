package level_test

// 別途の検証で確かめた性質を、実装そのものに対するプロパティベーステストにしたもの。

import (
	"math"
	"testing"
	"time"

	"bean-watcher/internal/level"
	"bean-watcher/internal/model"

	"pgregory.net/rapid"
)

const pbtToday = "2026-06-21"

func dateOffset(days int) string {
	tm, _ := time.Parse("2006-01-02", pbtToday)
	return tm.AddDate(0, 0, days).Format("2006-01-02")
}

func rank(s string) int {
	switch s {
	case level.BeanCRITICAL:
		return 0
	case level.BeanLOW:
		return 1
	}
	return 2
}

// 窓の日数: 1 未満は 1 日として数える。設定値 0・負・未設定（0）を多めに混ぜる。
func drawWindow(t *rapid.T) int {
	return rapid.OneOf(
		rapid.SampledFrom([]int{0, 0, -1, -3, 1, 2, 7}),
		rapid.IntRange(-10, 40),
	).Draw(t, "window")
}

func drawRecords(t *rapid.T, w int) []model.DailyRecord {
	// 窓の内側・窓の端・窓のすぐ外・未来の日付を混ぜる
	span := max(w, 1)
	offsets := rapid.OneOf(
		rapid.IntRange(-3, span+3),
		rapid.SampledFrom([]int{0, 1, span - 1, span, span + 1, -1}),
	)
	return rapid.SliceOfN(rapid.Custom(func(t *rapid.T) model.DailyRecord {
		return model.DailyRecord{
			Date: dateOffset(-offsets.Draw(t, "off")),
			Cups: rapid.IntRange(0, 12).Draw(t, "cups"),
		}
	}), 0, 15).Draw(t, "records")
}

// 平均は「窓に入る日数」で割る（数えた日数と割る数が同じ）。
// 窓が 0 や負でも +Inf/NaN にならない。
func TestPBT_AvgDividesByWindowDays(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawWindow(t)
		recs := drawRecords(t, w)
		fallback := rapid.SampledFrom([]float64{0.5, 1, 2, 3}).Draw(t, "fallback")
		days := max(w, 1)
		total, has := 0, false
		for _, r := range recs {
			off := -1
			for i := -5; i <= days+5; i++ {
				if dateOffset(-i) == r.Date {
					off = i
				}
			}
			if off >= 0 && off <= days-1 {
				total += r.Cups
				has = true
			}
		}
		d := model.Data{Usage: model.Usage{DailyRecords: recs}}
		cfg := model.Config{AvgWindowDays: w, FallbackCupsPerDay: fallback}
		got := level.AvgCupsPerDay(d, cfg, pbtToday)
		want := fallback
		if has {
			want = float64(total) / float64(days)
		}
		if math.IsNaN(got) || math.IsInf(got, 0) || got != want {
			t.Fatalf("w=%d got=%v want=%v recs=%v", w, got, want, recs)
		}
	})
}

// 窓 0 の過去の不具合の具体例: 豆 1 kg でも 1 杯飲んだだけで CRITICAL になってはいけない。
func TestPBT_ZeroWindowOneCupNotCritical(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := rapid.SampledFrom([]int{0, -1, -3}).Draw(t, "w")
		cups := rapid.IntRange(0, 3).Draw(t, "cups")
		d := model.Data{
			Beans: model.Beans{RemainingGrams: 1000},
			Usage: model.Usage{DailyRecords: []model.DailyRecord{{Date: pbtToday, Cups: cups}}},
		}
		cfg := model.Config{GramsPerCup: 15, AvgWindowDays: w, FallbackCupsPerDay: 2, LowDaysThreshold: 14, CriticalDaysThreshold: 7}
		if got := level.Beans(d, cfg, pbtToday); got != level.BeanOK {
			t.Fatalf("w=%d cups=%d level=%s（1000g は 14 日より持つので OK のはず）", w, cups, got)
		}
	})
}

// レベルは、残り日数 <= しきい値 を掛け算に直した式（モデル）と一致する。
// 窓の日数・杯数・1 杯の g・残り g・しきい値をランダムに振る。
func TestPBT_BeansMatchesIntegerModel(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := rapid.IntRange(-2, 30).Draw(t, "w")
		days := max(w, 1)
		cups := rapid.IntRange(1, 12).Draw(t, "cups") // 今日 1 日に全部入れる（窓内）
		gpc := rapid.IntRange(1, 30).Draw(t, "gpc")
		crit := rapid.IntRange(0, 20).Draw(t, "crit")
		low := crit + rapid.IntRange(0, 20).Draw(t, "lowExtra")
		grams := rapid.IntRange(0, 5000).Draw(t, "grams")
		// ちょうどしきい値になる残量を混ぜる（grams*days == T*cups*gpc になる値は割り切れるときだけ）
		if rapid.Bool().Draw(t, "atBoundary") {
			th := rapid.SampledFrom([]int{crit, low}).Draw(t, "th")
			if (th*cups*gpc)%days == 0 {
				grams = th*cups*gpc/days + rapid.IntRange(-1, 1).Draw(t, "delta")
				grams = max(grams, 0)
			}
		}
		d := model.Data{
			Beans: model.Beans{RemainingGrams: float64(grams)},
			Usage: model.Usage{DailyRecords: []model.DailyRecord{{Date: pbtToday, Cups: cups}}},
		}
		cfg := model.Config{GramsPerCup: gpc, AvgWindowDays: w, LowDaysThreshold: low, CriticalDaysThreshold: crit, FallbackCupsPerDay: 1}
		got := level.Beans(d, cfg, pbtToday)
		want := level.BeanOK
		if grams*days <= crit*cups*gpc {
			want = level.BeanCRITICAL
		} else if grams*days <= low*cups*gpc {
			want = level.BeanLOW
		}
		if got != want {
			t.Fatalf("w=%d cups=%d gpc=%d grams=%d crit=%d low=%d got=%s want=%s", w, cups, gpc, grams, crit, low, got, want)
		}
	})
}

// 豆が多いほど、レベルは悪くならない（OK >= LOW >= CRITICAL）。
func TestPBT_BeansMonotone(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := drawWindow(t)
		recs := drawRecords(t, w)
		crit := rapid.IntRange(0, 20).Draw(t, "crit")
		low := crit + rapid.IntRange(0, 20).Draw(t, "lowExtra")
		cfg := model.Config{
			GramsPerCup: rapid.IntRange(1, 30).Draw(t, "gpc"), AvgWindowDays: w,
			LowDaysThreshold: low, CriticalDaysThreshold: crit,
			FallbackCupsPerDay: rapid.SampledFrom([]float64{0, 0.5, 1, 3}).Draw(t, "fb"),
		}
		g1 := rapid.Float64Range(0, 5000).Draw(t, "g1")
		g2 := g1 + rapid.Float64Range(0, 5000).Draw(t, "dg")
		mk := func(g float64) model.Data {
			return model.Data{Beans: model.Beans{RemainingGrams: g}, Usage: model.Usage{DailyRecords: recs}}
		}
		l1 := level.Beans(mk(g1), cfg, pbtToday)
		l2 := level.Beans(mk(g2), cfg, pbtToday)
		if rank(l1) > rank(l2) {
			t.Fatalf("g1=%v(%s) <= g2=%v(%s) なのにレベルが悪化 cfg=%+v", g1, l1, g2, l2, cfg)
		}
	})
}
