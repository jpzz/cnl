package cfg

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ParseFile opens the config file and parses it.
func (c *Config) ParseFile(fileName string) error {
	absPath, err := filepath.Abs(fileName)
	if err == nil {
		c.mu.Lock()
		c.fileName = absPath
		c.mu.Unlock()
	}

	file, err := os.Open(fileName)
	if err != nil {
		return err
	}
	defer file.Close()

	tempRoot := make(section)
	p := &parser{
		config: &Config{CaseSensitive: c.CaseSensitive},
		reader: bufio.NewReader(file),
	}
	p.config.data.Store(tempRoot)

	if err := p.parse(); err != nil {
		return err
	}

	c.data.Store(tempRoot)
	return nil
}

// ParseBytes parses config from bytes.
func (c *Config) ParseBytes(conf []byte) error {
	tempRoot := make(section)
	p := &parser{
		config: &Config{CaseSensitive: c.CaseSensitive},
		reader: bufio.NewReader(bytes.NewReader(conf)),
	}
	p.config.data.Store(tempRoot)

	if err := p.parse(); err != nil {
		return err
	}

	c.data.Store(tempRoot)
	return nil
}

type parser struct {
	config          *Config
	reader          *bufio.Reader
	line            int
	inMultiline     bool
	multilineKey    string
	multilineVal    strings.Builder
	multilineQuotes string
	multilineBase   section
	currentSection  section
	scopeStack      []section
	order           []section
}

func (p *parser) parse() error {
	root := p.config.getRoot()
	p.order = []section{root}
	p.currentSection = root
	p.scopeStack = []section{root}

	for {
		p.line++
		row, err := p.reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}

		if p.inMultiline {
			if done := p.handleMultiline(row, err); done {
				if err == io.EOF {
					break
				}
				continue
			}
		}

		if err == io.EOF && len(row) == 0 {
			break
		}

		row = strings.TrimRight(row, "\r\n")
		if p.shouldSkip(row) {
			if err == io.EOF {
				break
			}
			continue
		}

		if strings.Contains(row, "${") {
			row = expandEnv(row)
		}

		currentLevel, _ := getTabCount(row)
		currentLevel++

		if sectionFromLevel, err := p.getCurrentSection(currentLevel); err == nil {
			p.currentSection = sectionFromLevel
		}

		if currentLevel == 1 && !strings.HasPrefix(strings.TrimSpace(row), "[") && len(p.order) > 1 {
			p.currentSection = p.order[len(p.order)-1]
		}

		row = strings.TrimSpace(row)
		if err := p.handleLine(row, currentLevel); err != nil {
			return err
		}

		if err == io.EOF {
			break
		}
	}
	return nil
}

func (p *parser) getCurrentSection(currentLevel int) (section, error) {
	levelCount := len(p.order)
	if currentLevel > levelCount {
		return nil, fmt.Errorf("syntax error: please check indentation.")
	}
	return p.order[currentLevel-1], nil
}

func (p *parser) updateOrAddLevel(currentLevel int, newSection section) (section, error) {
	levelCount := len(p.order)
	if currentLevel > levelCount {
		return nil, fmt.Errorf("syntax error: please check indentation.")
	}

	if currentLevel < levelCount {
		p.order[currentLevel] = newSection
		p.order = p.order[:currentLevel+1]
	} else if currentLevel == levelCount {
		p.order = append(p.order, newSection)
	}
	return newSection, nil
}

func (p *parser) shouldSkip(row string) bool {
	rowNospace := strings.TrimSpace(row)
	return len(rowNospace) == 0 || strings.HasPrefix(rowNospace, "#") || strings.HasPrefix(rowNospace, ";")
}

func (p *parser) handleMultiline(row string, err error) bool {
	trimmedRow := strings.TrimRight(row, "\r\n")
	if strings.TrimSpace(trimmedRow) == p.multilineQuotes || err == io.EOF {
		targetSec, lastKey := p.config.locateSection(p.multilineBase, p.config.formatKey(p.multilineKey))
		targetSec[lastKey] = strings.TrimRight(p.multilineVal.String(), "\n")
		p.inMultiline = false
		p.multilineVal.Reset()
		p.multilineKey = ""
		p.multilineQuotes = ""
		p.multilineBase = nil
		return true
	}
	p.multilineVal.WriteString(row)
	return false
}

func (p *parser) handleLine(row string, currentLevel int) error {
	if row == "" {
		return nil
	}

	if row == "}" {
		if len(p.scopeStack) > 1 {
			p.scopeStack = p.scopeStack[:len(p.scopeStack)-1]
			p.currentSection = p.scopeStack[len(p.scopeStack)-1]
		}
		return nil
	}

	if strings.HasSuffix(row, "{") {
		key := strings.TrimSpace(row[:len(row)-1])
		if key != "" {
			newSec := section{}
			baseSec := p.scopeStack[len(p.scopeStack)-1]
			targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
			targetSec[lastKey] = newSec
			
			p.scopeStack = append(p.scopeStack, newSec)
			p.currentSection = newSec
			p.updateOrAddLevel(currentLevel, newSec)
			return nil
		}
	}

	row = p.stripComment(row)
	if row == "" {
		return nil
	}

	if index := strings.Index(row, "="); index >= 0 {
		val := strings.TrimSpace(row[index+1:])
		if val == "'''" || val == "\"\"\"" {
			key := strings.TrimSpace(row[:index])
			p.inMultiline = true
			p.multilineKey = key
			p.multilineQuotes = val
			p.multilineBase = p.currentSection
			if currentLevel == 1 || (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
				p.multilineBase = p.config.getRoot()
			}
			return nil
		}
	}

	if strings.HasPrefix(row, "[[") && strings.HasSuffix(row, "]]") {
		return p.handleSliceSection(row, currentLevel)
	} else if strings.HasPrefix(row, "[") && strings.HasSuffix(row, "]") {
		return p.handleSection(row, currentLevel)
	} else if index := strings.Index(row, "="); index >= 0 {
		return p.handleAssignment(row, index, currentLevel)
	}
	return nil
}

func (p *parser) stripComment(row string) string {
	if row == "" {
		return ""
	}
	var inQuote bool
	var quoteChar byte
	for i := 0; i < len(row); i++ {
		char := row[i]
		if (char == '"' || char == '\'') && (i == 0 || row[i-1] != '\\') {
			if !inQuote {
				inQuote = true
				quoteChar = char
			} else if char == quoteChar {
				inQuote = false
			}
			continue
		}
		if !inQuote && (char == '#' || char == ';') {
			return strings.TrimSpace(row[:i])
		}
	}
	return strings.TrimSpace(row)
}

func (p *parser) handleSliceSection(row string, currentLevel int) error {
	key := strings.TrimSpace(row[2 : len(row)-2])
	key = p.stripQuotes(key)
	newSec := section{}
	p.updateOrAddLevel(currentLevel, newSec)
	
	baseSec := p.currentSection
	if (currentLevel == 1 && len(p.order) <= 1) || (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.getRoot()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	
	var newSlice []section
	if val, ok := targetSec[lastKey]; ok {
		if s, ok := val.([]section); ok {
			newSlice = append(s, newSec)
		} else {
			newSlice = []section{newSec}
		}
	} else {
		newSlice = []section{newSec}
	}
	targetSec[lastKey] = newSlice
	p.currentSection = newSec
	return nil
}

func (p *parser) handleSection(row string, currentLevel int) error {
	key := strings.TrimSpace(row[1 : len(row)-1])
	key = p.stripQuotes(key)
	newSec := section{}
	p.updateOrAddLevel(currentLevel, newSec)
	
	baseSec := p.currentSection
	if (currentLevel == 1 && len(p.order) <= 1) || (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.getRoot()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	targetSec[lastKey] = newSec
	p.currentSection = newSec
	return nil
}

func (p *parser) handleAssignment(row string, index int, currentLevel int) error {
	val := strings.TrimSpace(row[index+1:])
	val = p.stripQuotes(val)
	key := strings.TrimSpace(row[:index])
	
	baseSec := p.currentSection
	if (currentLevel == 1 && len(p.order) <= 1) || (strings.Contains(key, ".") && len(p.scopeStack) == 1) {
		baseSec = p.config.getRoot()
	}
	targetSec, lastKey := p.config.locateSection(baseSec, p.config.formatKey(key))
	targetSec[lastKey] = val
	return nil
}

func (p *parser) stripQuotes(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
