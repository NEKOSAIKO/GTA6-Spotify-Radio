package textnorm

import (
	"strings"
	"unicode"
)

// NormalizeForGTAWheel converts text for display on GTA VI's localized radio wheel.
// When romajiJP is true, Japanese Hiragana/Katakana are transliterated to readable
// Hepburn Romaji and common JP-only/Traditional Kanji are mapped to Simplified Chinese
// equivalents so Chinese/English GTA VI font atlases render every character cleanly
// instead of blank spaces or tofu boxes.
func NormalizeForGTAWheel(s string, romajiJP bool) string {
	if s == "" {
		return ""
	}
	s = normalizePunctAndFullwidth(s)
	if !romajiJP {
		return cleanSpaces(s)
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 16)

	var lastVowel rune
	for i := 0; i < len(runes); i++ {
		r := runes[i]

		// Normalize Katakana (U+30A1..U+30F6) to Hiragana (U+3041..U+3096) for unified table lookup
		hr, isKana := toHiragana(r)
		if !isKana {
			if r == 'ー' { // Katakana/Hiragana prolonged sound mark
				if lastVowel != 0 {
					b.WriteRune(lastVowel)
				} else {
					b.WriteByte('-')
				}
				continue
			}
			lastVowel = 0
			if repl, ok := jpToSimplifiedKanji[r]; ok {
				b.WriteRune(repl)
			} else {
				b.WriteRune(r)
			}
			continue
		}

		// Small tsu (っ/ッ): double the next consonant
		if hr == 'っ' {
			if i+1 < len(runes) {
				if nhr, ok := toHiragana(runes[i+1]); ok {
					nextRom := lookupKana(nhr, peekHiragana(runes, i+2))
					if len(nextRom) > 0 {
						c := nextRom[0]
						if c == 'c' && strings.HasPrefix(nextRom, "ch") {
							b.WriteByte('t')
						} else if isASCIIAlpha(c) && !isVowel(rune(c)) {
							b.WriteByte(c)
						}
					}
				}
			}
			continue
		}

		// Try 2-kana digraph first (e.g. きゃ, しゅ, ティ, ファ, ヴァ)
		if i+1 < len(runes) {
			if nhr, ok := toHiragana(runes[i+1]); ok {
				if rom, ok2 := kanaDigraphs[string([]rune{hr, nhr})]; ok2 {
					b.WriteString(rom)
					lastVowel = trailingVowel(rom)
					i++
					continue
				}
			}
		}

		if rom, ok := kanaSingle[hr]; ok {
			b.WriteString(rom)
			lastVowel = trailingVowel(rom)
		} else {
			lastVowel = 0
		}
	}

	return cleanSpaces(b.String())
}

func toHiragana(r rune) (rune, bool) {
	if r >= 0x3041 && r <= 0x3096 {
		return r, true
	}
	if r >= 0x30A1 && r <= 0x30F6 {
		return r - 0x60, true
	}
	return r, false
}

func peekHiragana(runes []rune, idx int) rune {
	if idx < 0 || idx >= len(runes) {
		return 0
	}
	hr, ok := toHiragana(runes[idx])
	if !ok {
		return 0
	}
	return hr
}

func lookupKana(a, b rune) string {
	if b != 0 {
		if rom, ok := kanaDigraphs[string([]rune{a, b})]; ok {
			return rom
		}
	}
	return kanaSingle[a]
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isVowel(r rune) bool {
	switch r {
	case 'a', 'i', 'u', 'e', 'o':
		return true
	}
	return false
}

func trailingVowel(s string) rune {
	for i := len(s) - 1; i >= 0; i-- {
		r := rune(s[i])
		if isVowel(r) {
			return r
		}
	}
	return 0
}

func normalizePunctAndFullwidth(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E:
			// Fullwidth ASCII variants (！＂＃...～) -> standard ASCII
			c := r - 0xFEE0
			if c == '~' {
				c = '-'
			}
			b.WriteRune(c)
		case r == 0x3000: // Ideographic space
			b.WriteByte(' ')
		case r == '〜' || r == '~' || r == '～' || r == '―' || r == '—' || r == '–':
			b.WriteByte('-')
		case r == '・' || r == '･' || r == '•':
			b.WriteByte(' ')
		case r == '「' || r == '『' || r == '【' || r == '《' || r == '〈':
			b.WriteByte('[')
		case r == '」' || r == '』' || r == '】' || r == '》' || r == '〉':
			b.WriteByte(']')
		case r == '、' || r == '，':
			b.WriteString(", ")
		case r == '。':
			b.WriteByte('.')
		case r == '☆' || r == '★' || r == '♪' || r == '♫' || r == '♡' || r == '♥' || r == '†' || r == '※':
			b.WriteByte('*')
		case r == '’' || r == '‘':
			b.WriteByte('\'')
		case r == '”' || r == '“':
			b.WriteByte('"')
		case r == '×':
			b.WriteByte('x')
		case r == '…':
			b.WriteString("...")
		default:
			if unicode.IsControl(r) {
				b.WriteByte(' ')
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func cleanSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	for _, r := range s {
		if r == ' ' || r == '\t' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

var kanaDigraphs = map[string]string{
	"きゃ": "kya", "きゅ": "kyu", "きょ": "kyo",
	"ぎゃ": "gya", "ぎゅ": "gyu", "ぎょ": "gyo",
	"しゃ": "sha", "しゅ": "shu", "しょ": "sho", "しぇ": "she",
	"じゃ": "ja", "じゅ": "ju", "じょ": "jo", "じぇ": "je",
	"ちゃ": "cha", "ちゅ": "chu", "ちょ": "cho", "ちぇ": "che",
	"ぢゃ": "ja", "ぢゅ": "ju", "ぢょ": "jo",
	"にゃ": "nya", "にゅ": "nyu", "にょ": "nyo",
	"ひゃ": "hya", "ひゅ": "hyu", "ひょ": "hyo",
	"びゃ": "bya", "びゅ": "byu", "びょ": "byo",
	"ぴゃ": "pya", "ぴゅ": "pyu", "ぴょ": "pyo",
	"みゃ": "mya", "みゅ": "myu", "みょ": "myo",
	"りゃ": "rya", "りゅ": "ryu", "りょ": "ryo",
	// Extended Katakana loanword digraphs (mapped via hiragana range)
	"ふぁ": "fa", "ふぃ": "fi", "ふぇ": "fe", "ふぉ": "fo", "ふゅ": "fyu",
	"てぃ": "ti", "てゅ": "tyu", "でぃ": "di", "でゅ": "dyu",
	"とぅ": "tu", "どぅ": "du",
	"うぃ": "wi", "うぇ": "we", "うぉ": "wo",
	"ゔぁ": "va", "ゔぃ": "vi", "ゔぇ": "ve", "ゔぉ": "vo", "ゔゅ": "vyu",
	"つぁ": "tsa", "つぃ": "tsi", "つぇ": "tse", "つぉ": "tso",
	"ちぃ": "chi", "いぇ": "ye",
}

var kanaSingle = map[rune]string{
	'あ': "a", 'い': "i", 'う': "u", 'え': "e", 'お': "o",
	'ぁ': "a", 'ぃ': "i", 'ぅ': "u", 'ぇ': "e", 'ぉ': "o",
	'か': "ka", 'き': "ki", 'く': "ku", 'け': "ke", 'こ': "ko",
	'が': "ga", 'ぎ': "gi", 'ぐ': "gu", 'げ': "ge", 'ご': "go",
	'さ': "sa", 'し': "shi", 'す': "su", 'せ': "se", 'そ': "so",
	'ざ': "za", 'じ': "ji", 'ず': "zu", 'ぜ': "ze", 'ぞ': "zo",
	'た': "ta", 'ち': "chi", 'つ': "tsu", 'て': "te", 'と': "to",
	'だ': "da", 'ぢ': "ji", 'づ': "zu", 'で': "de", 'ど': "do",
	'な': "na", 'に': "ni", 'ぬ': "nu", 'ね': "ne", 'の': "no",
	'は': "ha", 'ひ': "hi", 'ふ': "fu", 'へ': "he", 'ほ': "ho",
	'ば': "ba", 'び': "bi", 'ぶ': "bu", 'べ': "be", 'ぼ': "bo",
	'ぱ': "pa", 'ぴ': "pi", 'ぷ': "pu", 'ぺ': "pe", 'ぽ': "po",
	'ま': "ma", 'み': "mi", 'む': "mu", 'め': "me", 'も': "mo",
	'や': "ya", 'ゆ': "yu", 'よ': "yo",
	'ゃ': "ya", 'ゅ': "yu", 'ょ': "yo",
	'ら': "ra", 'り': "ri", 'る': "ru", 'れ': "re", 'ろ': "ro",
	'わ': "wa", 'ゐ': "wi", 'ゑ': "we", 'を': "wo", 'ん': "n",
	'ゎ': "wa", 'ゔ': "vu", 'ゕ': "ka", 'ゖ': "ke",
}

// Common Japanese Shinjitai & Traditional Kanji -> Simplified Chinese equivalents
// (ensures Simplified Chinese GTA VI font renders Japanese song titles cleanly).
var jpToSimplifiedKanji = map[rune]rune{
	'姫': '姬', '桜': '樱', '黒': '黑', '駅': '站', '園': '园', '學': '学',
	'愛': '爱', '夢': '梦', '風': '风', '雲': '云', '時': '时', '剣': '剑',
	'龍': '龙', '涙': '泪', '辺': '边', '気': '气', '転': '转', '変': '变',
	'実': '实', '聴': '听', '語': '语', '絵': '绘', '華': '华', '蒼': '苍',
	'紅': '红', '銀': '银', '鍵': '键', '響': '响', '麗': '丽', '鳥': '鸟',
	'魚': '鱼', '馬': '马', '電': '电', '車': '车', '門': '门', '開': '开',
	'間': '间', '見': '见', '東': '东', '國': '国', '図': '图', '書': '书',
	'話': '话', '読': '读', '買': '买', '売': '卖', '長': '长', '広': '广',
	'応': '应', '帰': '归', '戦': '战', '歳': '岁', '決': '决', '済': '济',
	'満': '满', '無': '无', '焼': '烧', '熱': '热', '現': '现', '発': '发',
	'総': '总', '線': '线', '続': '续', '縁': '缘', '脳': '脑', '艦': '舰',
	'観': '观', '訳': '译', '証': '证', '詩': '诗', '説': '说', '誰': '谁',
	'論': '论', '譲': '让', '貝': '贝', '責': '责', '贈': '赠', '輝': '辉',
	'輪': '轮', '軽': '轻', '遠': '远', '還': '还', '鉄': '铁', '鎮': '镇',
	'鏡': '镜', '闘': '斗', '陽': '阳', '際': '际', '雑': '杂', '離': '离',
	'霊': '灵', '顔': '颜', '願': '愿', '飛': '飞', '飲': '饮', '飾': '饰',
	'館': '馆', '駆': '驱', '驚': '惊', '髪': '发', '鳴': '鸣', '鶴': '鹤',
	'楽': '乐', '悪': '恶', '亜': '亚', '囲': '围', '為': '为', '衛': '卫',
	'塩': '盐', '億': '亿', '価': '价', '仮': '假', '壊': '坏', '覚': '觉',
	'歓': '欢', '勧': '劝', '巻': '卷', '寛': '宽', '漢': '汉', '関': '关',
	'戯': '戏', '擬': '拟', '犠': '牺', '拠': '据', '挙': '举', '暁': '晓',
	'極': '极', '緊': '紧', '謹': '谨', '勲': '勋', '薫': '薰', '経': '经',
	'蛍': '萤', '継': '继', '撃': '击', '圏': '圈', '検': '检', '権': '权',
	'献': '献', '県': '县', '険': '险', '顕': '显', '験': '验', '厳': '严',
	'効': '效', '構': '构', '鉱': '矿', '穀': '谷', '砕': '碎', '斎': '斋',
	'剤': '剂', '殺': '杀', '桟': '栈', '蚕': '蚕', '賛': '赞', '糸': '丝',
	'歯': '齿', '児': '儿', '湿': '湿', '釈': '释', '収': '收', '従': '从',
	'渋': '涩', '獣': '兽', '縦': '纵', '粛': '肃', '処': '处', '緒': '绪',
	'奨': '奖', '乗': '乘', '剰': '剩', '壌': '壤', '嬢': '娘', '浄': '净',
	'畳': '叠', '醸': '酿', '嘱': '嘱', '触': '触', '寝': '寝', '慎': '慎',
	'粋': '粹', '酔': '醉', '随': '随', '髄': '髓', '瀬': '濑', '斉': '齐',
	'摂': '摄', '節': '节', '専': '专', '浅': '浅', '潜': '潜', '繊': '纤',
	'践': '践', '銭': '钱', '禅': '禅', '壮': '壮', '捜': '搜', '挿': '插',
	'巣': '巢', '聡': '聪', '荘': '庄', '装': '装', '騒': '骚', '増': '增',
	'臓': '脏', '蔵': '藏', '対': '对', '帯': '带', '滞': '滞', '滝': '泷',
	'択': '择', '沢': '泽', '単': '单', '担': '担', '胆': '胆', '団': '团',
	'弾': '弹', '断': '断', '談': '谈', '値': '值', '遅': '迟', '昼': '昼',
	'鋳': '铸', '庁': '厅', '墜': '坠', '逓': '递', '伝': '传', '党': '党',
	'灯': '灯', '徳': '德', '独': '独', '届': '届', '縄': '绳', '弐': '贰',
	'悩': '恼', '覇': '霸', '廃': '废', '拝': '拜', '麦': '麦', '抜': '拔',
	'蛮': '蛮', '浜': '滨', '払': '拂', '仏': '佛', '併': '并', '並': '并',
	'弁': '辩', '舗': '铺', '歩': '步', '穂': '穗', '宝': '宝', '豊': '丰',
	'翻': '翻', '毎': '每', '脈': '脉', '戻': '戾', '薬': '药', '与': '与',
	'誉': '誉', '揺': '摇', '様': '样', '謡': '谣', '頼': '赖', '覧': '览',
	'両': '两', '猟': '猎', '緑': '绿', '塁': '垒', '類': '类', '励': '励',
	'隷': '隶', '齢': '龄', '暦': '历', '歴': '历', '練': '练', '錬': '炼',
	'労': '劳', '楼': '楼', '録': '录', '湾': '湾',
	'櫻': '樱', '戀': '恋', '聲': '声', '氣': '气', '樂': '乐', '轉': '转',
	'變': '变', '實': '实', '聽': '听', '繪': '绘', '劍': '剑', '淚': '泪',
	'邊': '边', '廣': '广', '應': '应', '歸': '归', '戰': '战', '歲': '岁',
	'濟': '济', '滿': '满', '燒': '烧', '發': '发', '總': '总', '續': '续',
	'腦': '脑', '觀': '观', '譯': '译', '證': '证', '讓': '让', '輕': '轻',
	'鐵': '铁', '鬥': '斗', '雜': '杂', '靈': '灵', '驅': '驱', '髮': '发',
	'絆': '绊', '葉': '叶', '綺': '绮', '記': '记', '憶': '忆', '跡': '迹',
	'運': '运', '約': '约', '課': '课', '業': '业', '絶': '绝', '義': '义',
	'劇': '剧', '場': '场', '達': '达', '詞': '词', '嵐': '岚', '霧': '雾',
	'氷': '冰', '騎': '骑', '憂': '忧', '鬱': '郁', '曖': '暧', '鐘': '钟',
}
