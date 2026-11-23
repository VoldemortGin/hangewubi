// 对应 src/trie.rs
package hangewubi

import (
	"sort"
	"testing"
)

func TestTrieExactMatch(t *testing.T) {
	trie := NewTrie()
	trie.Insert("a", 0)
	trie.Insert("aa", 1)
	trie.Insert("aad", 2)
	trie.Insert("aadk", 3)

	assertEq(t, trie.ExactMatch("a"), []int{0})
	assertEq(t, trie.ExactMatch("aa"), []int{1})
	assertEq(t, trie.ExactMatch("aad"), []int{2})
	assertEq(t, trie.ExactMatch("aadk"), []int{3})
	assertEq(t, len(trie.ExactMatch("b")), 0)
	assertEq(t, len(trie.ExactMatch("aadx")), 0)
}

func TestTriePrefixMatch(t *testing.T) {
	trie := NewTrie()
	trie.Insert("a", 0)
	trie.Insert("aa", 1)
	trie.Insert("aad", 2)
	trie.Insert("ab", 3)

	results := trie.PrefixMatch("a")
	sort.Ints(results)
	assertEq(t, results, []int{0, 1, 2, 3})

	results = trie.PrefixMatch("aa")
	sort.Ints(results)
	assertEq(t, results, []int{1, 2})

	assertEq(t, len(trie.PrefixMatch("b")), 0)
}

func TestTrieWildcardMatch(t *testing.T) {
	trie := NewTrie()
	trie.Insert("ab", 0)
	trie.Insert("ac", 1)
	trie.Insert("ad", 2)
	trie.Insert("bb", 3)

	// z 替代第二位
	results := trie.WildcardMatch("az")
	sort.Ints(results)
	assertEq(t, results, []int{0, 1, 2})

	// z 替代第一位
	results = trie.WildcardMatch("zb")
	sort.Ints(results)
	assertEq(t, results, []int{0, 3})
}
