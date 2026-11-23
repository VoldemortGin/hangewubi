// 对应 src/trie.rs
package hangewubi

import "sort"

// Trie 五笔编码 Trie 树，支持精确匹配、前缀匹配与 z 万能键匹配。
// 子节点按字节升序保存（对应 Rust 的 BTreeMap<u8, TrieNode>），保证遍历顺序确定。
type Trie struct {
	root trieNode
}

type trieNode struct {
	keys     []byte
	children []*trieNode
	// 该节点对应的候选词索引列表
	values []int
}

// NewTrie 创建空 Trie
func NewTrie() *Trie {
	return &Trie{}
}

func (n *trieNode) child(b byte) *trieNode {
	i := sort.Search(len(n.keys), func(i int) bool { return n.keys[i] >= b })
	if i < len(n.keys) && n.keys[i] == b {
		return n.children[i]
	}
	return nil
}

func (n *trieNode) childOrInsert(b byte) *trieNode {
	i := sort.Search(len(n.keys), func(i int) bool { return n.keys[i] >= b })
	if i < len(n.keys) && n.keys[i] == b {
		return n.children[i]
	}
	c := &trieNode{}
	n.keys = append(n.keys, 0)
	copy(n.keys[i+1:], n.keys[i:])
	n.keys[i] = b
	n.children = append(n.children, nil)
	copy(n.children[i+1:], n.children[i:])
	n.children[i] = c
	return c
}

func (t *Trie) find(code string) *trieNode {
	node := &t.root
	for i := 0; i < len(code); i++ {
		node = node.child(code[i])
		if node == nil {
			return nil
		}
	}
	return node
}

// Insert 插入编码及对应的候选词索引
func (t *Trie) Insert(code string, valueIndex int) {
	node := &t.root
	for i := 0; i < len(code); i++ {
		node = node.childOrInsert(code[i])
	}
	node.values = append(node.values, valueIndex)
}

// ExactMatch 精确匹配：返回该编码对应的所有候选词索引
func (t *Trie) ExactMatch(code string) []int {
	node := t.find(code)
	if node == nil {
		return nil
	}
	return node.values
}

// PrefixMatch 前缀匹配：返回所有以该前缀开头的编码对应的候选词索引（先序、子节点按字节升序）
func (t *Trie) PrefixMatch(prefix string) []int {
	node := t.find(prefix)
	if node == nil {
		return nil
	}
	var results []int
	collectAll(node, &results)
	return results
}

// HasPrefix 是否存在以 prefix 为前缀的编码（节点只由 Insert 创建，存在即其下必有条目）
func (t *Trie) HasPrefix(prefix string) bool {
	return t.find(prefix) != nil
}

// WildcardMatch Z 键万能键匹配：z 可替代任意字母（等长匹配）
func (t *Trie) WildcardMatch(pattern string) []int {
	var results []int
	wildcardEach(&t.root, pattern, 0, func(i int) { results = append(results, i) })
	return results
}

// wildcardEach 按 WildcardMatch 的顺序逐个产出匹配的候选词索引（不分配结果切片）
func wildcardEach(node *trieNode, pattern string, pos int, fn func(int)) {
	if pos == len(pattern) {
		for _, v := range node.values {
			fn(v)
		}
		return
	}
	b := pattern[pos]
	if b == 'z' {
		// z 是万能键，匹配所有子节点
		for _, c := range node.children {
			wildcardEach(c, pattern, pos+1, fn)
		}
	} else if c := node.child(b); c != nil {
		wildcardEach(c, pattern, pos+1, fn)
	}
}

// wildcardAny 是否存在 WildcardMatch 会返回的索引（找到即停）
func wildcardAny(node *trieNode, pattern string, pos int) bool {
	if pos == len(pattern) {
		return len(node.values) > 0
	}
	b := pattern[pos]
	if b == 'z' {
		for _, c := range node.children {
			if wildcardAny(c, pattern, pos+1) {
				return true
			}
		}
		return false
	}
	if c := node.child(b); c != nil {
		return wildcardAny(c, pattern, pos+1)
	}
	return false
}

func collectAll(node *trieNode, results *[]int) {
	*results = append(*results, node.values...)
	for _, c := range node.children {
		collectAll(c, results)
	}
}

// eachValue 按 collectAll 的顺序（先序、子节点按字节升序）逐个产出候选词索引（不分配结果切片）
func eachValue(node *trieNode, fn func(int)) {
	for _, v := range node.values {
		fn(v)
	}
	for _, c := range node.children {
		eachValue(c, fn)
	}
}
