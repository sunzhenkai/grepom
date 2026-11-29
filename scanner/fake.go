package scanner

import (
	"regexp"
	"strings"
)

// IgnoreReason 说明一条发现项为何被判定为明显假值而自动忽略。
type IgnoreReason string

const (
	// IgnorePlaceholder 表示值是字面占位符（如 sk-YOUR_TOKEN），出现在任何位置都会被忽略。
	IgnorePlaceholder IgnoreReason = "placeholder"
	// 以下原因只凭值自身的假值证据成立；值出现在在用配置位置时会被否决，保持报告。
	IgnoreSequential IgnoreReason = "sequential-key"  // 密钥前缀 + 顺序主体
	IgnoreTestMarker IgnoreReason = "test-marker-key" // 测试/假值标记 + key 形状 + 纯词表主体
	IgnoreDictionary IgnoreReason = "dictionary-key"  // 密钥前缀 + 纯词表主体
	IgnoreIdentifier IgnoreReason = "identifier"      // 整个值是标识符（如 access_token）
	IgnoreSequence   IgnoreReason = "sequence-blocks" // 多段顺序组合
)

const (
	// fakeMaxSecretLen 是参与判定的值的长度上限，超过视为多行内容（如 PEM），不自动排除。
	fakeMaxSecretLen = 120
	// fakeNeverRule 是永不自动排除的规则：测试夹具里也可能放着真实格式的私钥。
	fakeNeverRule = "private-key"
)

var (
	// fakeMarkers 是值自己声明「测试 / 假值」的词。
	fakeMarkers = wordSet(
		"test", "tests", "testing", "fake", "dummy", "mock", "stub", "example", "examples",
		"sample", "samples", "fixture", "fixtures", "placeholder", "bogus", "invalid",
		"notreal", "foobar",
	)
	// fakePlaceholderWords 是字面占位词。
	fakePlaceholderWords = wordSet(
		"your", "yours", "changeme", "replace", "replaceme", "insert", "todo", "here",
		"redacted", "hidden", "masked", "omitted",
	)
	// fakeNouns 是可以和标记 / 前缀搭配出现的词。
	// 刻意不含 password / passwd / pwd：口令形状的值不自动排除。
	fakeNouns = wordSet(
		"key", "keys", "api", "apikey", "token", "tokens", "secret", "secrets", "access",
		"auth", "admin", "integration", "unit", "credential", "credentials", "creds",
		"client", "bearer", "write", "read", "master", "private", "public", "sk", "pk", "tok",
	)
	// fakeKeyNouns 用来区分值是 key 形状还是口令形状。
	fakeKeyNouns = wordSet(
		"key", "keys", "api", "apikey", "token", "tokens", "secret", "secrets",
		"credential", "credentials", "creds",
	)
	// fakeIdentNouns 用来识别「变量名当值」的标识符形占位。
	fakeIdentNouns = wordSet("key", "apikey", "token", "secret", "api", "access")
	// fakeVocab 是纯词表主体允许出现的全部词。
	fakeVocab = unionSets(fakeMarkers, fakePlaceholderWords, fakeNouns)

	// fakeKeyPrefixRe 匹配密钥形前缀。前缀只说明「这是 key 不是口令」，本身不构成排除理由。
	fakeKeyPrefixRe = regexp.MustCompile(`(?i)^(?:sk|pk|tok|key|api|apikey|token|access|ak|ghp|gho|ghu|ghs|ghr|xox[abprs]|hf|glpat|shpat|sk-ant|sk-proj|sk-live|dop_v1|npm|pat|vercel|netlify|ya29)[-_]|^(?:akia|asia|aiza)`)
	// fakeRunRe 匹配字母数字连续段。
	fakeRunRe = regexp.MustCompile(`[A-Za-z0-9]+`)
	// fakeBlockRe 把连续段切成纯字母块与纯数字块。
	fakeBlockRe = regexp.MustCompile(`[A-Za-z]+|[0-9]+`)
	// fakeTemplateRe 匹配模板语法。
	fakeTemplateRe = regexp.MustCompile(`<[^>]+>|\{\{`)
	// fakeLiveConfigRe 匹配「在用配置」位置：真密钥最常出现在这里，
	// 所以这些位置上除字面占位符外一律不自动排除。
	fakeLiveConfigRe = regexp.MustCompile(`(?i)(?:^|/)\.env(?:\.[^/]+)?$` +
		`|(?:^|/)(?:Dockerfile[^/]*|docker-compose[^/]*\.ya?ml|compose[^/]*\.ya?ml)$` +
		`|(?:^|/)\.github/workflows/|(?:^|/)\.gitlab-ci\.ya?ml$|(?:^|/)\.codeup/` +
		`|(?:^|/)(?:Jenkinsfile|azure-pipelines[^/]*\.ya?ml|bitbucket-pipelines[^/]*\.ya?ml)$` +
		`|\.tf(?:vars)?$|(?:^|/)(?:k8s|kubernetes|helm|charts|manifests|deploy|deployment|ansible|infra)/` +
		`|(?:^|/)src/main/(?:resources|config)/|(?:^|/)(?:config|configs)/` +
		`|application[-\w]*\.(?:ya?ml|properties)$|(?:^|/)settings\.py$` +
		`|(?:^|/)\.(?:npmrc|pypirc|netrc)$|[^/]*credentials?\.(?:ya?ml|json|ini|cfg|toml|env)$` +
		`|(?:^|/)(?:\.aws/)?credentials$|secrets?\.(?:ya?ml|json|env|toml)$|\.(?:pem|key|p12|pfx)$` +
		`|(?:^|/)(?:Makefile|justfile|Taskfile\.ya?ml)$`)
	// fakeLiveConfigExemptRe 匹配 .env 系列里的示例文件，它们不算在用配置。
	fakeLiveConfigExemptRe = regexp.MustCompile(`(?i)\.env\.(?:example|sample|template|tmpl|dist|defaults)$`)
)

// Classify 判断一条发现项的值是否「明显不可能是真实凭据」。
//
// 排除只凭值自身的证据；file 只用来否决（在用配置位置），绝不用来授予。
// 返回值为 false 时表示该发现项必须照常报告。
func Classify(secret, file, rule string) (IgnoreReason, bool) {
	if rule == fakeNeverRule || len(secret) > fakeMaxSecretLen {
		return "", false
	}

	trivial, words := decompose(secret)

	// T1 占位符：没有哪个真实凭据字面上是 sk-YOUR_TOKEN，任何位置都忽略。
	if fakeTemplateRe.MatchString(secret) || (trivial && hasAny(words, fakePlaceholderWords)) {
		return IgnorePlaceholder, true
	}

	// T2：值层面有假值证据，但在用配置位置能否决。
	stripped, prefixed := stripKeyPrefix(secret)
	var reason IgnoreReason
	if prefixed {
		if body := fakeRunRe.FindAllString(stripped, -1); len(body) > 0 && isSequentialBody(body) {
			reason = IgnoreSequential
		}
	}
	if reason == "" && trivial {
		switch {
		case hasAny(words, fakeMarkers) && (prefixed || hasAny(words, fakeKeyNouns)):
			// 带「测试 / 假值」字样，且值是 key 形状；test123、test-password 这类口令形状不排除。
			reason = IgnoreTestMarker
		case prefixed:
			reason = IgnoreDictionary
		case countLetterRuns(stripped) >= 2 && hasAny(words, fakeIdentNouns) && !strings.ContainsAny(secret, "0123456789"):
			reason = IgnoreIdentifier
		}
	}
	if reason == "" && multiBlockSequence(secret) {
		reason = IgnoreSequence
	}
	if reason == "" {
		return "", false
	}
	if isLiveConfig(file) {
		return "", false
	}
	return reason, true
}

// decompose 做严格分解：每个字母块必须是词表词或顺序串，每个数字块不超过 4 位或是顺序串。
// 返回是否全部平凡，以及切分中用到的词（小写）。
func decompose(secret string) (bool, map[string]struct{}) {
	stripped, _ := stripKeyPrefix(secret)
	trivial := true
	words := map[string]struct{}{}
	for _, run := range fakeRunRe.FindAllString(stripped, -1) {
		for _, hump := range splitHumps(run) {
			if isDigits(hump) {
				if len(hump) > 4 && !monotonic(hump) {
					trivial = false
				}
				continue
			}
			if monotonic(hump) {
				continue
			}
			ok, used := segmentHump(hump)
			if !ok {
				trivial = false
				continue
			}
			for w := range used {
				words[w] = struct{}{}
			}
		}
	}
	return trivial, words
}

// stripKeyPrefix 去掉值开头的密钥形前缀，并返回是否存在前缀。
func stripKeyPrefix(secret string) (string, bool) {
	loc := fakeKeyPrefixRe.FindStringIndex(secret)
	if loc == nil || loc[0] != 0 {
		return secret, false
	}
	return secret[loc[1]:], true
}

// isSequentialBody 判断去掉前缀后的主体是否全部是顺序串且总长不少于 8 位。
func isSequentialBody(runs []string) bool {
	total := 0
	for _, r := range runs {
		if !monotonic(r) && !monotonicMixed(r) {
			return false
		}
		total += len(r)
	}
	return total >= 8
}

// multiBlockSequence 判断值是否是无前缀的多段顺序组合，
// 如 abcd1234efgh5678、abcdefgh12345678、1234567890abcdefghij。
func multiBlockSequence(secret string) bool {
	for _, run := range fakeRunRe.FindAllString(secret, -1) {
		blocks := fakeBlockRe.FindAllString(run, -1)
		alpha, digits := 0, 0
		allSequential := true
		for _, b := range blocks {
			if isDigits(b) {
				digits++
			} else {
				alpha++
			}
			if len(b) < 4 || !monotonic(b) {
				allSequential = false
			}
		}
		if alpha >= 2 && digits >= 2 && allSequential {
			return true
		}
		if alpha == 1 && digits == 1 && allSequential && len(blocks) == 2 &&
			len(blocks[0]) >= 8 && len(blocks[1]) >= 8 {
			return true
		}
	}
	return false
}

// splitHumps 把一个字母数字连续段按驼峰与字母 / 数字边界拆成小块。
// 一串大写字母后跟小写时，最后一个大写字母归下一个驼峰块（XMLHttp → XML, Http）。
func splitHumps(run string) []string {
	var humps []string
	for i := 0; i < len(run); {
		j := i
		switch c := run[i]; {
		case c >= '0' && c <= '9':
			for j < len(run) && run[j] >= '0' && run[j] <= '9' {
				j++
			}
		case c >= 'a' && c <= 'z':
			for j < len(run) && run[j] >= 'a' && run[j] <= 'z' {
				j++
			}
		default:
			for j < len(run) && run[j] >= 'A' && run[j] <= 'Z' {
				j++
			}
			if j < len(run) && run[j] >= 'a' && run[j] <= 'z' {
				if j-i > 1 {
					j--
				}
				for j < len(run) && run[j] >= 'a' && run[j] <= 'z' {
					j++
				}
			}
		}
		humps = append(humps, run[i:j])
		i = j
	}
	return humps
}

// segmentHump 判断字母块能否恰好切成词表词（每词至少 2 个字符，不允许任意短碎片），
// 并返回所有合法切分中用到的词（小写）。
func segmentHump(hump string) (bool, map[string]struct{}) {
	s := strings.ToLower(hump)
	n := len(s)
	// reachEnd[i] 表示 s[i:] 可以被切分。
	reachEnd := make([]bool, n+1)
	reachEnd[n] = true
	for i := n - 2; i >= 0; i-- {
		for j := i + 2; j <= n; j++ {
			if reachEnd[j] && inSet(s[i:j]) {
				reachEnd[i] = true
				break
			}
		}
	}
	if !reachEnd[0] {
		return false, nil
	}
	// 从头再走一遍，收集落在完整切分路径上的词。
	used := map[string]struct{}{}
	reachStart := make([]bool, n+1)
	reachStart[0] = true
	for i := 0; i < n; i++ {
		if !reachStart[i] {
			continue
		}
		for j := i + 2; j <= n; j++ {
			w := s[i:j]
			if !inSet(w) {
				continue
			}
			reachStart[j] = true
			if reachEnd[j] {
				used[w] = struct{}{}
			}
		}
	}
	return true, used
}

// monotonic 判断整段是否严格递增或递减 1：数字模 10、字母模 26（允许 z→a 绕回）。
// 字母至少 3 位、数字至少 4 位才算。
func monotonic(s string) bool {
	if len(s) < 3 || (!isDigits(s) && !isLetters(s)) {
		return false
	}
	if isDigits(s) {
		if len(s) < 4 {
			return false
		}
		steps := map[int]struct{}{}
		for i := 1; i < len(s); i++ {
			steps[(int(s[i])-int(s[i-1])+10)%10] = struct{}{}
		}
		return len(steps) == 1 && (hasKey(steps, 1) || hasKey(steps, 9))
	}
	steps := map[int]struct{}{}
	for i := 1; i < len(s); i++ {
		steps[(int(lower(s[i]))-int(lower(s[i-1]))+26)%26] = struct{}{}
	}
	return len(steps) == 1 && (hasKey(steps, 1) || hasKey(steps, 25))
}

// monotonicMixed 判断字母数字交错的段里，字母子序列与数字子序列是否各自单调（a1b2c3d4），长度至少 8。
func monotonicMixed(run string) bool {
	if len(run) < 8 {
		return false
	}
	var letters, digits []byte
	for i := 0; i < len(run); i++ {
		switch c := run[i]; {
		case c >= '0' && c <= '9':
			digits = append(digits, c)
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			letters = append(letters, c)
		}
	}
	if len(letters) == 0 || len(digits) == 0 {
		return false
	}
	return monotonic(string(letters)) && monotonic(string(digits))
}

// isLiveConfig 判断文件是否位于在用配置位置。
func isLiveConfig(file string) bool {
	return fakeLiveConfigRe.MatchString(file) && !fakeLiveConfigExemptRe.MatchString(file)
}

// countLetterRuns 统计含字母的连续段数量。
func countLetterRuns(s string) int {
	n := 0
	for _, r := range fakeRunRe.FindAllString(s, -1) {
		if !isDigits(r) {
			n++
		}
	}
	return n
}

func wordSet(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

func unionSets(sets ...map[string]struct{}) map[string]struct{} {
	m := map[string]struct{}{}
	for _, s := range sets {
		for w := range s {
			m[w] = struct{}{}
		}
	}
	return m
}

func hasAny(words map[string]struct{}, set map[string]struct{}) bool {
	for w := range words {
		if _, ok := set[w]; ok {
			return true
		}
	}
	return false
}

func inSet(word string) bool {
	_, ok := fakeVocab[word]
	return ok
}

func hasKey(m map[int]struct{}, k int) bool {
	_, ok := m[k]
	return ok
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isLetters(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIAlpha(s[i]) {
			return false
		}
	}
	return true
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
