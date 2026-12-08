package textnorm

import "testing"

func TestNormalizeForGTAWheel(t *testing.T) {
	cases := []struct {
		in       string
		romajiJP bool
		want     string
	}{
		{
			in:       "ray - 超かぐや姫！ Version",
			romajiJP: true,
			want:     "ray - 超kaguya姬! Version",
		},
		{
			in:       "かぐや(cv.夏吉ゆうこ)",
			romajiJP: true,
			want:     "kaguya(cv.夏吉yuuko)",
		},
		{
			in:       "初星学園",
			romajiJP: true,
			want:     "初星学园",
		},
		{
			in:       "アイドル - YOASOBI",
			romajiJP: true,
			want:     "aidoru - YOASOBI",
		},
		{
			in:       "ずっと真夜中でいいのに。",
			romajiJP: true,
			want:     "zutto真夜中deiinoni.",
		},
		{
			in:       "キャッチ・ザ・モーメント",
			romajiJP: true,
			want:     "kyatchi za moomento",
		},
		{
			in:       "晴天 - 周杰伦",
			romajiJP: true,
			want:     "晴天 - 周杰伦",
		},
		{
			in:       "かぐや姫",
			romajiJP: false,
			want:     "かぐや姫",
		},
	}

	for _, tc := range cases {
		got := NormalizeForGTAWheel(tc.in, tc.romajiJP)
		if got != tc.want {
			t.Errorf("NormalizeForGTAWheel(%q, %v) = %q, want %q", tc.in, tc.romajiJP, got, tc.want)
		}
	}
}
