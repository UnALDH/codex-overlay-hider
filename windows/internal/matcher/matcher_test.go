package matcher

import (
	"testing"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

func TestMatcherTargetsAndNegatives(t *testing.T) {
	m := New(config.DefaultRules())
	rect := version.Rect{Left: 0, Top: 0, Right: 1536, Bottom: 960}

	cases := []struct {
		name string
		c    WindowCandidate
		want bool
	}{
		{
			name: "skydive_exe_match",
			c:    WindowCandidate{HWND: 1, PID: 100, ExeName: "Skydive.exe", ExePath: `C:\Program Files\WindowsApps\OpenAI.Codex\app\resources\skydive\Skydive.exe`, ClassName: "WinUIDesktopWin32WindowClass", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "openai_skydive_taskbar_match",
			c:    WindowCandidate{HWND: 2, PID: 101, ExeName: "openai-skydive-taskbar.exe", ClassName: "OverlayClass", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "codex_computer_use_swift_match",
			c:    WindowCandidate{HWND: 3, PID: 102, ExeName: "codex-computer-use-swift.exe", ClassName: "SwiftOverlayWindow", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "path_marker_oai_cua_renamed_exe",
			c:    WindowCandidate{HWND: 4, PID: 103, ExeName: "helper-v2.exe", ExePath: `C:\Users\u\runtimes\node_modules\@oai\cua\bin\windows\helper-v2.exe`, ClassName: "CursorOverlay", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "path_marker_oai_sky_renamed_exe",
			c:    WindowCandidate{HWND: 5, PID: 104, ExeName: "sky-helper.exe", ExePath: `C:\x\node_modules\@oai\sky\bin\windows\sky-helper.exe`, ClassName: "BorderOverlay", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "exclude_main_codex_exe",
			c:    WindowCandidate{HWND: 6, PID: 105, ExeName: "Codex.exe", ClassName: "Chrome_WidgetWin_1", Title: "Codex", Visible: true, Rect: rect},
			want: false,
		},
		{
			name: "exclude_cua_driver_pseudoconsole",
			c:    WindowCandidate{HWND: 7, PID: 106, ExeName: "cua-driver.exe", ClassName: "PseudoConsoleWindow", Visible: true, Rect: version.Rect{Right: 14, Bottom: 14}},
			want: false,
		},
		{
			name: "exclude_dwm_cloaked",
			c:    WindowCandidate{HWND: 8, PID: 107, ExeName: "Skydive.exe", ClassName: "WinUIDesktopWin32WindowClass", Visible: true, Cloaked: true, Rect: rect},
			want: false,
		},
		{
			name: "exclude_initially_hidden_internal_window",
			c:    WindowCandidate{HWND: 9, PID: 108, ExeName: "Skydive.exe", ClassName: "InternalMsgWnd", Visible: false, Rect: rect},
			want: false,
		},
		{
			name: "keep_tracking_already_hidden_by_us",
			c:    WindowCandidate{HWND: 10, PID: 109, ExeName: "Skydive.exe", ClassName: "WinUIDesktopWin32WindowClass", Visible: false, IsAlreadyHiddenByUs: true, Rect: rect},
			want: true,
		},
		{
			name: "allow_skydive_even_if_title_is_codex",
			c:    WindowCandidate{HWND: 11, PID: 110, ExeName: "Skydive.exe", ClassName: "OverlayClass", Title: "Codex", Visible: true, Rect: rect},
			want: true,
		},
		{
			name: "exclude_main_title_for_path_marker_unknown_exe",
			c:    WindowCandidate{HWND: 13, PID: 111, ExeName: "unknown-shell.exe", ExePath: `C:\x\node_modules\@oai\sky\bin\unknown-shell.exe`, ClassName: "OtherClass", Title: "Codex", Visible: true, Rect: rect},
			want: false,
		},
		{
			name: "exclude_self_process",
			c:    WindowCandidate{HWND: 12, PID: 999, SelfPID: 999, ExeName: "Skydive.exe", ClassName: "Any", Visible: true, Rect: rect},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := m.Match(tc.c)
			if got.Matched != tc.want {
				t.Fatalf("Match() = %+v, want matched=%v", got, tc.want)
			}
		})
	}
}

func TestMatcherRespectsDisabledProcess(t *testing.T) {
	rules := config.DefaultRules()
	rules.DisabledProcesses = []string{"skydive.exe"}
	m := New(rules)
	d := m.Match(WindowCandidate{
		HWND:      20,
		PID:       200,
		ExeName:   "Skydive.exe",
		ClassName: "Overlay",
		Visible:   true,
		Rect:      version.Rect{Right: 100, Bottom: 100},
	})
	if d.Matched || d.Reason != "disabled_process" {
		t.Fatalf("expected disabled_process rejection, got %+v", d)
	}
}
