package diffstream

import (
	"fmt"
	"testing"
)

// BenchmarkCommentStoreListForFile 测量仓库存在 200 条评审评论时按单文件过滤读取的耗时与分配。
func BenchmarkCommentStoreListForFile(b *testing.B) {
	store := NewCommentStore()
	for i := range 200 {
		store.Add("/repo/demo", DiffComment{
			Path:      fmt.Sprintf("internal/pkg%02d/file_%02d.go", i%10, i%40),
			Side:      CommentSideNew,
			StartLine: 10 + i%50,
			EndLine:   12 + i%50,
			Excerpt:   []string{"+line one", "+line two", "+line three"},
			Body:      fmt.Sprintf("Review note #%d checking boundary condition.", i),
		})
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		items := store.ListForFile("/repo/demo", "internal/pkg00/file_00.go")
		if len(items) == 0 {
			b.Fatal("expected comments for target file")
		}
	}
}
