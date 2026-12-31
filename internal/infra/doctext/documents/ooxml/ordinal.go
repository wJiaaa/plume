// ordinal.go 把列表序号按 OOXML 的编号格式写成数字、字母、罗马数字或中文数字。
package ooxml

import (
	"fmt"
	"strconv"
	"strings"
)

// FormatListOrdinal 按 OOXML 列表格式名将序号转换为数字、字母、罗马数字或中文数字；不认识的格式写成阿拉伯数字。
func FormatListOrdinal(numFmt string, n int) string {
	switch strings.ToLower(strings.TrimSpace(numFmt)) {
	case "lowerletter", "alphalcperiod", "alphalcparenr", "alphalcparenboth":
		return letterOrdinal('a', n)
	case "upperletter", "alphaucperiod", "alphaucparenr", "alphaucparenboth":
		return letterOrdinal('A', n)
	case "lowerroman", "romanlcperiod", "romanlcparenr":
		return strings.ToLower(toSimpleRoman(n))
	case "upperroman", "romanucperiod", "romanucparenr":
		return toSimpleRoman(n)
	case "decimalzero":
		return fmt.Sprintf("%02d", n)
	case "chinesecounting", "chinesecountingthousand", "taiwanesecounting", "taiwanesecountingthousand", "japanesecounting":
		return chineseOrdinal(n, []rune("零一二三四五六七八九"), []rune("十百千"), false)
	case "chineselegalsimplified":
		return chineseOrdinal(n, []rune("零壹贰叁肆伍陆柒捌玖"), []rune("拾佰仟"), true)
	case "ideographlegaltraditional":
		return chineseOrdinal(n, []rune("零壹貳參肆伍陸柒捌玖"), []rune("拾佰仟"), true)
	case "ideographdigital", "taiwanesedigital", "japanesedigitaltenthousand":
		return digitOrdinal(n, []rune("〇一二三四五六七八九"))
	case "decimalfullwidth", "decimalfullwidth2":
		return digitOrdinal(n, []rune("０１２３４５６７８９"))
	case "ideographtraditional":
		return cycleOrdinal(n, []rune("甲乙丙丁戊己庚辛壬癸"))
	case "ideographzodiac":
		return cycleOrdinal(n, []rune("子丑寅卯辰巳午未申酉戌亥"))
	case "decimalenclosedcircle", "decimalenclosedcirclechinese":
		return blockOrdinal(n, '①')
	case "decimalenclosedparen":
		return blockOrdinal(n, '⑴')
	case "decimalenclosedfullstop":
		return blockOrdinal(n, '⒈')
	default:
		return strconv.Itoa(n)
	}
}

// letterOrdinal 按 Word 的规则续写：z 之后是 aa、bb，不是 ab。
func letterOrdinal(first rune, n int) string {
	if n <= 0 || n > 26*20 {
		return strconv.Itoa(n)
	}
	return strings.Repeat(string(first+rune((n-1)%26)), (n-1)/26+1)
}

func cycleOrdinal(n int, names []rune) string {
	if n <= 0 || n > len(names) {
		return strconv.Itoa(n)
	}
	return string(names[n-1])
}

// blockOrdinal 用 Unicode 里连续的 20 个带圈、带括号或带点数字，超出范围写普通数字。
func blockOrdinal(n int, first rune) string {
	if n <= 0 || n > 20 {
		return strconv.Itoa(n)
	}
	return string(first + rune(n-1))
}

func digitOrdinal(n int, digits []rune) string {
	if n < 0 {
		return strconv.Itoa(n)
	}
	var b strings.Builder
	for _, d := range strconv.Itoa(n) {
		b.WriteRune(digits[d-'0'])
	}
	return b.String()
}

// chineseOrdinal 写成带数位的中文数字，如 一百零一。普通写法把开头的「一十」省成「十」，大写数字不省。
func chineseOrdinal(n int, digits, units []rune, formal bool) string {
	if n <= 0 || n > 9999 {
		return strconv.Itoa(n)
	}
	text := strconv.Itoa(n)
	var b strings.Builder
	zero := false
	for i, d := range text {
		if d == '0' {
			zero = true
			continue
		}
		if zero {
			b.WriteRune(digits[0])
			zero = false
		}
		place := len(text) - 1 - i
		if formal || place != 1 || d != '1' || i > 0 {
			b.WriteRune(digits[d-'0'])
		}
		if place > 0 {
			b.WriteRune(units[place-1])
		}
	}
	return b.String()
}

func toSimpleRoman(n int) string {
	if n <= 0 || n >= 4000 {
		return fmt.Sprintf("%d", n)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}
