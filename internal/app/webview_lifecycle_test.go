package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/billgone/feicraft/internal/webview"
)

// TestModulesManagerNotCreatedBeforeModulesSection 钉住 WebView 生命周期：
// 主聊天/通讯录等普通视图渲染不得提前创建 WebView Manager（原 viewDetail
// 每次渲染都无条件 ensureModules，登录后即构造 Manager 与命名会话），
// 只有真正进入复杂模块 section 才创建。
func TestModulesManagerNotCreatedBeforeModulesSection(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	t.Cleanup(func() { _ = controller.Close() })
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	if err := a.ConfigureWave3(Wave3Options{
		Modules: func(coremodel.SessionData) (*webview.Manager, error) {
			calls++
			return nil, fmt.Errorf("测试不创建真实 WebView")
		},
	}); err != nil {
		t.Fatal(err)
	}
	a.waveAccount = "acct_1"
	tester := ui.NewTesterWith(func(c *ui.Context) { a.viewDetail(c, a.nativeState()) }, 900, 600,
		ui.TesterOptions{Now: time.Unix(1, 0), Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if calls != 0 {
		t.Fatalf("未进入复杂模块 section 就创建了 WebView Manager，calls=%d", calls)
	}
	a.selectSection(sectionModules)
	if calls != 1 {
		t.Fatalf("进入复杂模块 section 应创建 Manager，calls=%d", calls)
	}
}
