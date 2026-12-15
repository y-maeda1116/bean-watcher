package notify_test

// 別途の検証で確かめた性質を、実装そのものに対するプロパティベーステストにしたもの。
// 各テストはモデル（素朴な書き方）と実装を比べる差分テストになっている。

import (
	"testing"
	"time"

	"bean-watcher/internal/level"
	"bean-watcher/internal/model"
	"bean-watcher/internal/notify"

	"pgregory.net/rapid"
)

const pbtToday = "2026-06-21"

var beanLevels = []string{level.BeanOK, level.BeanLOW, level.BeanCRITICAL}

func beanRank(s string) int {
	switch s {
	case level.BeanLOW:
		return 1
	case level.BeanCRITICAL:
		return 2
	}
	return 0
}

// 豆: 悪くなったときだけ通知する（OK -> CRITICAL の 2 段飛びも通知）。
func TestPBT_BeanNotifyIffWorse(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prev := rapid.SampledFrom(beanLevels).Draw(t, "prev")
		cur := rapid.SampledFrom(beanLevels).Draw(t, "cur")
		got := notify.ComputeDiff(model.NotifyState{Beans: prev}, notify.Levels{Beans: cur}).Beans
		if want := beanRank(prev) < beanRank(cur); got != want {
			t.Fatalf("prev=%s cur=%s got=%v want=%v", prev, cur, got, want)
		}
	})
	// 2 段飛び
	if !notify.ComputeDiff(model.NotifyState{Beans: level.BeanOK}, notify.Levels{Beans: level.BeanCRITICAL}).Beans {
		t.Fatal("OK -> CRITICAL は通知する")
	}
}

// 豆: 毎回今のレベルを保存するので、同じレベルが続く間は 2 回目以降は通知しない。
func TestPBT_BeanNoRepeat(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prev := rapid.SampledFrom(beanLevels).Draw(t, "prev")
		cur := rapid.SampledFrom(beanLevels).Draw(t, "cur")
		repeats := rapid.IntRange(1, 5).Draw(t, "repeats")
		state := model.NotifyState{Beans: prev}
		// 1 回目: 状態を今のレベルに更新する（runNotify と同じ）
		notify.ComputeDiff(state, notify.Levels{Beans: cur})
		state.Beans = cur
		for i := 0; i < repeats; i++ {
			if notify.ComputeDiff(state, notify.Levels{Beans: cur}).Beans {
				t.Fatalf("同じレベル %s が続くのに通知した", cur)
			}
		}
	})
}

var maintLevels = []string{"", level.MaintOK, level.MaintDUE}

// 手入れ: DUE になったときだけ通知する。OK・未設定では通知しない。
// 前回が未設定（空）で今回が OK のとき通知しない（過去の不具合の境界）。
func TestPBT_MaintNotifyOnlyOnDue(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		prev := rapid.SampledFrom(maintLevels).Draw(t, "prev")
		cur := rapid.SampledFrom(maintLevels).Draw(t, "cur")
		d := notify.ComputeDiff(
			model.NotifyState{Descaling: prev, Grinder: prev},
			notify.Levels{Descaling: cur, Grinder: cur},
		)
		want := cur == level.MaintDUE && prev != level.MaintDUE
		if d.Descaling != want || d.Grinder != want {
			t.Fatalf("prev=%q cur=%q got=%+v want=%v", prev, cur, d, want)
		}
		if cur != level.MaintDUE && (d.Descaling || d.Grinder) {
			t.Fatalf("DUE 以外 (%q) で通知した", cur)
		}
	})
	for _, prev := range []string{"", level.MaintOK} {
		d := notify.ComputeDiff(model.NotifyState{Descaling: "", Grinder: prev}, notify.Levels{Descaling: level.MaintOK, Grinder: level.MaintOK})
		if d.Descaling || d.Grinder {
			t.Fatalf("前回 %q・今回 OK で通知した", prev)
		}
	}
}

func dateOffset(base string, days int) string {
	tm, err := time.Parse("2006-01-02", base)
	if err != nil {
		panic(err)
	}
	return tm.AddDate(0, 0, days).Format("2006-01-02")
}

// 手入れのレベル: 日数か杯数のどちらかがしきい値を超えたら DUE、未設定なら判定しない。
func TestPBT_MaintenanceLevel(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		thDays := rapid.IntRange(0, 400).Draw(t, "thDays")
		thShots := rapid.IntRange(0, 2000).Draw(t, "thShots")
		// しきい値ちょうど・±1 を多めに混ぜる
		days := rapid.OneOf(
			rapid.IntRange(0, 800),
			rapid.SampledFrom([]int{0, thDays - 1, thDays, thDays + 1}),
		).Draw(t, "days")
		if days < 0 {
			days = 0
		}
		shots := rapid.OneOf(
			rapid.IntRange(0, 4000),
			rapid.SampledFrom([]int{0, thShots - 1, thShots, thShots + 1}),
		).Draw(t, "shots")
		lastShots := rapid.IntRange(0, 5000).Draw(t, "lastShots")
		set := rapid.Bool().Draw(t, "set")

		st := model.MaintenanceState{LastShots: lastShots}
		if set {
			st.LastDate = dateOffset(pbtToday, -days)
		}
		th := model.Threshold{ThresholdDays: thDays, ThresholdShots: thShots}
		got := level.Maintenance(st, th, lastShots+shots, pbtToday)

		var want string
		switch {
		case !set:
			want = ""
		case thDays < days || thShots < shots:
			want = level.MaintDUE
		default:
			want = level.MaintOK
		}
		if got != want {
			t.Fatalf("set=%v days=%d shots=%d thDays=%d thShots=%d got=%q want=%q", set, days, shots, thDays, thShots, got, want)
		}
	})
}
