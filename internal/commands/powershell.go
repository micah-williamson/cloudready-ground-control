package commands

import (
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// LookPowerShell says what is in a command of PowerShell.
func LookPowerShell(command string) Found { return shown(powershell(command, 0), command) }

// LookEither is for a command that can be of bash or of PowerShell. It finds what either of them would.
func LookEither(command string) Found {
	f := Look(command)
	f.and(LookPowerShell(command))
	return shown(f, command)
}

// word is one of a command, without its quotes.
type word struct {
	text   string
	quoted bool // All or a part of it was in quotes
}

// line is one command of a text.
type line struct {
	words  []word
	called bool // It starts with "&" or ".", so the first word is a program, whatever it looks like
}

// script is a text of PowerShell, taken apart.
type script struct {
	lines  []line
	inner  []string // Commands in "$( … )" in a string
	writes bool     // A redirect changes a file
	broken bool     // Something in it has no end

	now      line
	word     strings.Builder
	has      bool // There is a word, which can be empty
	quoted   bool
	redirect bool // The next word is where a redirect leads
}

func (s *script) add(r ...rune) {
	s.word.WriteString(string(r))
	s.has = true
}

func (s *script) endWord() {
	if !s.has {
		return
	}
	w := word{s.word.String(), s.quoted}
	s.word.Reset()
	s.has, s.quoted = false, false
	switch {
	case s.redirect:
		s.redirect = false
		to := strings.ToLower(w.text)
		s.writes = s.writes || to != "$null" && to != "nul" && to != "/dev/null"
	case w.text == "--%" && !w.quoted: // Only says how to read the rest
	default:
		s.now.words = append(s.now.words, w)
	}
}

func (s *script) endLine() {
	s.endWord()
	if len(s.now.words) > 0 {
		s.lines = append(s.lines, s.now)
		s.now = line{}
	}
}

// PowerShell takes these as quotes and dashes too.
var alike = strings.NewReplacer("‘", "'", "’", "'", "‚", "'", "‛", "'", "“", `"`, "”", `"`, "„", `"`, "–", "-", "—", "-", "―", "-", "\r\n", "\n")

func parse(text string) *script {
	s := &script{}
	t := []rune(alike.Replace(text))
	at := func(i int) rune {
		if i < len(t) {
			return t[i]
		}
		return 0
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c == '`':
			i++
			switch next := at(i); next {
			case '\n':
				s.endWord()
			case 0:
			case 'n':
				// A new line in a word. In a word without quotes, the letter is what counts, as in "pu`sh"
				s.add(next)
			default:
				s.add(next)
			}
		case c == '\n' || c == ';' || c == '|' || c == '(' || c == ')' || c == '}':
			s.endLine()
		case c == '{':
			s.endLine()
		case c == '&':
			if at(i+1) == '&' {
				i++
				s.endLine()
				continue
			}
			s.endLine()
			s.now.called = true
		case c == '.' && !s.has && len(s.now.words) == 0 && (at(i+1) == ' ' || at(i+1) == '"' || at(i+1) == '\''):
			s.now.called = true
		case c == ',' || unicode.IsSpace(c):
			s.endWord()
		case c == '#' && !s.has:
			for i+1 < len(t) && t[i+1] != '\n' {
				i++
			}
		case c == '<' && at(i+1) == '#':
			end := strings.Index(string(t[i:]), "#>")
			if end < 0 {
				s.broken = true
				i = len(t)
				continue
			}
			i += len([]rune(string(t[i:])[:end])) + 1
		case c == '>':
			// What is before it can be the number of a stream, as in "2>"
			if before := s.word.String(); s.has && !s.quoted && (before == "*" || len(before) == 1 && before >= "1" && before <= "6") {
				s.word.Reset()
				s.has = false
			}
			s.endWord()
			if at(i+1) == '>' {
				i++
			}
			if at(i+1) == '&' && unicode.IsDigit(at(i+2)) { // Such as "2>&1", which writes no file
				i += 2
				continue
			}
			s.redirect = true
		case c == '$' && at(i+1) == '{': // A name in braces, such as ${env:ProgramFiles(x86)}
			for ; i < len(t) && t[i] != '}'; i++ {
				s.add(t[i])
			}
			s.add('}')
		case c == '=' && s.has && !s.quoted && strings.HasPrefix(s.word.String(), "$"):
			name := strings.TrimRight(s.word.String(), "+-*/%?")
			s.word.Reset()
			s.add([]rune(name)...)
			s.endWord()
			s.add('=')
			s.endWord()
		case (c == '+' || c == '-' || c == '*' || c == '/') && at(i+1) == '=' && !s.has:
			s.add('=')
			s.endWord()
			i++
		case c == '@' && (at(i+1) == '\'' || at(i+1) == '"'):
			i = s.here(t, i+1)
		case c == '\'' || c == '"':
			i = s.quote(t, i)
		default:
			s.add(c)
		}
	}
	s.endLine()
	return s
}

// quote reads a string that begins at i, and gives where it ends.
func (s *script) quote(t []rune, i int) int {
	mark := t[i]
	s.has, s.quoted = true, true
	for i++; i < len(t); i++ {
		c := t[i]
		switch {
		case c == mark && i+1 < len(t) && t[i+1] == mark: // Twice is once
			s.add(mark)
			i++
		case c == mark:
			return i
		case mark == '"' && c == '`' && i+1 < len(t):
			i++
			s.add(t[i])
		case mark == '"' && c == '$' && i+1 < len(t) && t[i+1] == '(':
			end := closing(t, i+1)
			s.inner = append(s.inner, string(t[i+2:end]))
			s.add(t[i:min(end+1, len(t))]...)
			i = end
		default:
			s.add(c)
		}
	}
	s.broken = true
	return i
}

// closing finds the parenthesis that ends the one at i.
func closing(t []rune, i int) int {
	deep, mark := 0, rune(0)
	for ; i < len(t); i++ {
		switch c := t[i]; {
		case mark != 0:
			if c == mark {
				mark = 0
			}
		case c == '\'' || c == '"':
			mark = c
		case c == '`':
			i++
		case c == '(':
			deep++
		case c == ')':
			if deep--; deep == 0 {
				return i
			}
		}
	}
	return len(t)
}

// here reads a string over several lines, such as @' … '@, whose quote is at i.
func (s *script) here(t []rune, i int) int {
	mark := string(t[i])
	rest := string(t[i+1:])
	first, rest, ok := strings.Cut(rest, "\n")
	if !ok || strings.TrimSpace(first) != "" { // Not one after all
		return s.quote(t, i)
	}
	rest = "\n" + rest
	end := strings.Index(rest, "\n"+mark+"@")
	if end < 0 {
		s.broken = true
		return len(t)
	}
	body := []rune(strings.TrimPrefix(rest[:end], "\n"))
	s.add(body...)
	s.quoted = true
	if mark == `"` {
		for j := 0; j+1 < len(body); j++ {
			if body[j] == '$' && body[j+1] == '(' && (j == 0 || body[j-1] != '`') {
				e := closing(body, j+1)
				s.inner = append(s.inner, string(body[j+2:e]))
				j = e
			}
		}
	}
	return i + 1 + len([]rune(first)) + len([]rune(rest[:end])) + 2
}

// Words of the language in front of a command.
var keywords = []string{"if", "elseif", "else", "while", "do", "until", "try", "catch", "finally", "foreach", "return", "exit", "throw", "break", "continue"}

var (
	// A lone "$" or "@" is what is left in front of "(" or "{"
	variable = regexp.MustCompile(`^([$@]|\$(\{[^}]*\}|[\w:]+|[?^$]))$`)
	amount   = regexp.MustCompile(`^-?\d+(\.\d+)?([kmg]b)?$`)
)

func powershell(text string, depth int) (f Found) {
	if depth > deepest {
		return Found{Other: true}
	}
	s := parse(text)
	if s.broken {
		f = roughly(text)
	}
	f.Other = f.Other || s.writes
	for _, one := range s.inner {
		f.and(powershell(one, depth+1))
	}
	for _, l := range s.lines {
		words := l.words
		value := func(w word) bool { return w.quoted || variable.MatchString(w.text) || amount.MatchString(w.text) }
		// What only puts a value somewhere runs nothing. What comes after "=" can be a command
		// A type can stand in front, such as "[string] $x". In a table, a name without "$" is put there
		for len(words) > 1 && !l.called && !words[0].quoted && strings.HasPrefix(words[0].text, "[") && strings.HasSuffix(words[0].text, "]") {
			words = words[1:]
		}
		for len(words) > 1 && !l.called && words[1].text == "=" && !words[1].quoted {
			// Variables of the environment can make a program start another one
			f.Other = f.Other || strings.HasPrefix(strings.ToLower(strings.TrimLeft(words[0].text, "${")), "env:")
			words = words[2:]
			if len(words) == 1 && value(words[0]) {
				words = nil
			}
		}
		for !l.called && len(words) > 0 && !words[0].quoted && slices.Contains(keywords, strings.ToLower(words[0].text)) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		if !l.called {
			// An expression, such as "$x", "$x -eq 0" or "$x in $all", or a value by itself
			if variable.MatchString(words[0].text) && (len(words) == 1 || strings.HasPrefix(words[1].text, "-") || words[1].text == "in") {
				continue
			}
			if len(words) == 1 && value(words[0]) {
				continue
			}
		}
		args := make([]string, len(words))
		for i, w := range words {
			args[i] = w.text
			if i > 0 && variable.MatchString(w.text) {
				args[i] = unknown
			}
		}
		called := call(args, depth)
		called.written(text)
		f.and(called)
	}
	return f
}

// values are the words that aren't options.
func values(args []string) (all []string) {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			all = append(all, a)
		}
	}
	return all
}

// commandPrompt is what cmd.exe gets. Git Bash writes "//c" for "/c".
func commandPrompt(args []string, depth int) Found {
	for i, a := range args {
		if flag := strings.ToLower(strings.TrimLeft(a, "/")); strings.HasPrefix(a, "/") && (flag == "c" || flag == "k" || flag == "r") {
			return powershell(strings.ReplaceAll(strings.Join(args[i+1:], " "), "^", ""), depth)
		}
	}
	return Found{}
}

// option says whether a is a short form of the option of PowerShell with that name.
func option(a, name string) bool {
	if len(a) < 2 || a[0] != '-' && a[0] != '/' {
		return false
	}
	return strings.HasPrefix(name, strings.ToLower(a[1:]))
}

// toPowerShell is what powershell.exe or pwsh get.
func toPowerShell(args []string, depth int) (f Found) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case option(a, "command") || option(a, "commandwithargs") || strings.EqualFold(a, "-cwa"):
			f.and(powershell(strings.Join(args[i+1:], " "), depth))
			return f
		case option(a, "encodedcommand") || strings.EqualFold(a, "-ec"):
			if i+1 >= len(args) {
				return f
			}
			data, err := base64.StdEncoding.DecodeString(args[i+1])
			if err != nil || len(data)%2 != 0 {
				f.Other = true
				return f
			}
			text := make([]uint16, len(data)/2)
			for j := range text {
				text[j] = binary.LittleEndian.Uint16(data[2*j:])
			}
			f.and(powershell(string(utf16.Decode(text)), depth))
			return f
		case option(a, "file"):
			f.goes(first(args[i+1:]))
			return f
		case option(a, "executionpolicy") || strings.EqualFold(a, "-ep") || option(a, "windowstyle") || option(a, "workingdirectory") || strings.EqualFold(a, "-wd") ||
			option(a, "inputformat") || option(a, "outputformat") || option(a, "version") || option(a, "configurationname") || option(a, "settingsfile"):
			i++
		case strings.HasPrefix(a, "-"):
		default:
			// Without an option, pwsh takes it as a script, and Windows PowerShell as a command
			f.goes(a)
			f.and(powershell(strings.Join(args[i:], " "), depth))
			return f
		}
	}
	return f
}

// startProcess is what Start-Process, or "start" of cmd.exe, starts.
func startProcess(args []string, depth int) (f Found) {
	file, rest := "", []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case option(a, "filepath") && i+1 < len(args):
			i++
			file = args[i]
		case (option(a, "argumentlist") || strings.EqualFold(a, "-args")) && i+1 < len(args):
			i++
			rest = append(rest, args[i])
		case option(a, "workingdirectory") || option(a, "redirectstandardinput") || option(a, "redirectstandardoutput") || option(a, "redirectstandarderror") ||
			option(a, "verb") || option(a, "windowstyle") || option(a, "credential") || option(a, "environment"):
			i++
		case strings.HasPrefix(a, "-"):
			if len(rest) > 0 { // An argument of the program, after "-ArgumentList"
				rest = append(rest, a)
			}
		case strings.HasPrefix(a, "/") && len(a) == 2 && file == "": // An option of "start" in cmd.exe
		case a == "" && file == "": // The title of its window there
		default:
			if file == "" {
				file = a
			} else {
				rest = append(rest, a)
			}
		}
	}
	if file == "" {
		return f
	}
	// The arguments can be one string
	all := []string{file}
	for _, a := range rest {
		if a == unknown {
			all = append(all, a)
		} else {
			all = append(all, strings.Fields(strings.NewReplacer(`"`, "", "'", "").Replace(a))...)
		}
	}
	return call(all, depth)
}
