package layout

import (
	"testing"

	"browser/css"
)

func TestFullSizeKana(t *testing.T) {
	for in, want := range map[string]string{
		"ぁっゃゎゕゖ": "あつやわかけ",
		"ァッャヮヵヶ": "アツヤワカケ",
		"ㇰㇳㇷ゚ㇿ":  "クトプロ",
		"ｧｮｯ":    "ｱﾖﾂ",
		"\U0001b132\U0001b151\U0001b155\U0001b167": "こゑコン",
		"あアｱa字": "あアｱa字",
	} {
		if got := transformText(in, css.TextTransformFullSizeKana); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}
