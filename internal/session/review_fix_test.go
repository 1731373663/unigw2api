package session

import "testing"

// TestExtractKeyTopLevelConversationBeatsMetadataUserID 审核发现 5：ExtractKey 的
// 文档顺序是 metadata.conversation_id → metadata.conversationId → conversation_id →
// conversationId → metadata.user_id。修复前 metadata.user_id 抢在顶层 conversation_id
// 之前返回，同一 user 的所有会话会共用一个 sticky key。
func TestExtractKeyTopLevelConversationBeatsMetadataUserID(t *testing.T) {
	cases := []struct {
		body string
		want string
	}{
		{`{"metadata":{"user_id":"mu"},"conversation_id":"top"}`, "top"},
		{`{"metadata":{"user_id":"mu"},"conversationId":"top-camel"}`, "top-camel"},
		{`{"metadata":{"user_id":"mu"}}`, "mu"}, // 仍作为最后兜底
		{`{"metadata":{"conversation_id":"mc","user_id":"mu"},"conversation_id":"top"}`, "mc"},
	}
	for _, c := range cases {
		if got := ExtractKey([]byte(c.body)); got != c.want {
			t.Errorf("ExtractKey(%s)=%q want %q", c.body, got, c.want)
		}
	}
}
