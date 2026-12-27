package ot

import "testing"

func TestCJKLanguageTags(t *testing.T) {
	for lang, want := range map[string]string{
		"zh-Hant-HK": "ZHH", "zh-Hant-MO": "ZHH", "ZH_hant_hk": "ZHH",
		"zh-Hant-x-HK": "ZHT", "zh-Hant-u-rg-hk": "ZHT", "zh-x-hant": "ZHS",
		"zh-Hans-HK": "ZHS", "zh-Bopo": "ZHT",
	} {
		if tags := languageTags(lang); len(tags) == 0 || tags[0] != MakeTag(want) {
			t.Errorf("%s: got %v, want %s first", lang, tags, want)
		}
	}
}
