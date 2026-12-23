// Package sqlcheck は、DBに送る前にSQLが1つのSELECT文かどうかを調べる。
//
// ここは早い段階で分かりやすく断るための関門で、最終的な防御ではない。
// SELECTの形をした書き込みは internal/pg が止める。WITH の中の DELETE などは実行前に計画を見て断り、
// SELECT INTO や書き込む関数は読み取り専用トランザクションが止める。
package sqlcheck

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Select は sql が1つのSELECT文なら、末尾のセミコロンを除いて返す。
func Select(sql string) (string, error) {
	sql = strings.TrimPrefix(sql, "\ufeff")
	toks, err := tokenize(sql)
	if err != nil {
		return "", err
	}
	end := len(sql)
	for i, t := range toks {
		if t.text != ";" {
			continue
		}
		if i != len(toks)-1 {
			return "", errors.New("SELECT文は1つだけ指定できます(セミコロンの後に続きがあります)")
		}
		end, toks = t.pos, toks[:i]
	}

	first := ""
	for _, t := range toks {
		if t.text != "(" {
			first = t.text
			break
		}
	}
	switch first {
	case "SELECT", "WITH":
	case "":
		return "", errors.New("SQLが空です。SELECT文を指定してください")
	default:
		return "", errors.New("SELECT文だけを受け付けます(先頭が " + first + " です)")
	}
	return sql[:end], nil
}

// token は、注釈・文字列・引用符つき識別子を除いた語か記号。語は大文字にそろえる。
type token struct {
	text string
	pos  int
}

func tokenize(s string) ([]token, error) {
	var toks []token
	for i := 0; i < len(s); {
		c := s[i]
		rest := s[i:]
		switch {
		case strings.IndexByte(" \t\r\n\f\v", c) >= 0:
			i++
		case strings.HasPrefix(rest, "--"):
			n := strings.IndexAny(rest, "\r\n")
			if n < 0 {
				n = len(rest)
			}
			i += n
		case strings.HasPrefix(rest, "/*"):
			n := commentLen(rest)
			if n < 0 {
				return nil, errors.New("SQLの注釈 /* が閉じていません")
			}
			i += n
		case c == '\'' || c == '"':
			n := quotedLen(rest, false)
			if n < 0 {
				return nil, errors.New("SQLの引用符が閉じていません")
			}
			toks = append(toks, token{"引用符", i})
			i += n
		case c == '$':
			n := dollarQuotedLen(rest)
			if n < 0 {
				return nil, errors.New("SQLのドル引用符が閉じていません")
			}
			toks = append(toks, token{"$", i})
			i += n
		case isIdentStart(c):
			n := 1
			for n < len(rest) && (isIdentStart(rest[n]) || isDigit(rest[n]) || rest[n] == '$') {
				n++
			}
			word := strings.ToUpper(rest[:n])
			if word == "E" && n < len(rest) && rest[n] == '\'' { // E'...' は \' を含められる
				for more := true; more; {
					q := quotedLen(rest[n:], true)
					if q < 0 {
						return nil, errors.New("SQLの引用符が閉じていません")
					}
					n += q
					// 改行をはさんで次の引用符があれば、同じ文字列の続き
					gap := len(rest[n:]) - len(strings.TrimLeft(rest[n:], " \t\r\n\f\v"))
					more = strings.ContainsAny(rest[n:n+gap], "\r\n") && strings.HasPrefix(rest[n+gap:], "'")
					if more {
						n += gap
					}
				}
			}
			toks = append(toks, token{word, i})
			i += n
		default:
			_, n := utf8.DecodeRuneInString(rest)
			toks = append(toks, token{rest[:n], i})
			i += n
		}
	}
	return toks, nil
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// commentLen は入れ子を許す /* */ の長さを返す。閉じていなければ -1。
func commentLen(s string) int {
	depth := 0
	for i := 0; i+1 < len(s); {
		switch s[i : i+2] {
		case "/*":
			depth++
			i += 2
		case "*/":
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return -1
}

// quotedLen は s[0] の引用符で始まる部分の長さを返す。閉じていなければ -1。
func quotedLen(s string, backslash bool) int {
	q := s[0]
	for i := 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\':
			i++
		case s[i] == q && i+1 < len(s) && s[i+1] == q:
			i++
		case s[i] == q:
			return i + 1
		}
	}
	return -1
}

// dollarQuotedLen は $tag$...$tag$ の長さを返す。$1 など引用でない $ なら 1。
func dollarQuotedLen(s string) int {
	n := 1
	for n < len(s) && (isIdentStart(s[n]) || n > 1 && isDigit(s[n])) {
		n++
	}
	if n >= len(s) || s[n] != '$' {
		return 1
	}
	tag := s[:n+1]
	end := strings.Index(s[len(tag):], tag)
	if end < 0 {
		return -1
	}
	return len(tag)*2 + end
}
