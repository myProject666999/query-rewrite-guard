package guard

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// vocabulary and synonyms mirror the specification's acceptance data.
var vocab = []string{
	"不", "没有", "无", "非", "支持", "怎么", "如何", "申请", "的", "多久",
	"免费", "退货", "会", "吗", "可以", "包邮", "七天", "理由", "退钱", "退款",
	"取消", "订单", "到账", "运费", "发票", "开具",
}

var synonyms = map[string][]string{
	"退款": {"退钱", "返款"},
	"取消": {"撤销", "作废"},
	"订单": {"订购单"},
	"到账": {"入账", "到款"},
	"运费": {"快递费", "邮费"},
	"发票": {"收据"},
	"开具": {"开出"},
}

// stubModel returns a fixed answer, or a fixed answer plus an error.
type stubModel struct {
	cands []string
	err   error
	calls int
}

func (s *stubModel) Rewrite(ctx context.Context, query string) ([]string, error) {
	s.calls++
	return s.cands, s.err
}

func newGuard(model Model) *Guard {
	return New(vocab, synonyms, model)
}

func TestTokenCount(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"怎么取消订单", 6},
		{"怎么取消订购单", 7},
		{"不支持退款的订单怎么申请", 12},
		{"不支持退款的订购单怎么申请", 13},
		{"订单A1B2C3D4E5怎么取消", 9},
		{"订购单A1B2C3D4E5怎么取消", 10},
		{"", 0},
		{" ，。", 0},
		{"a", 1},
		{"abcd", 1},
		{"abcde", 2},
		{"abcdefgh", 2},
	}
	for _, tt := range tests {
		if got := TokenCount(tt.text); got != tt.want {
			t.Errorf("TokenCount(%q) = %d, want %d", tt.text, got, tt.want)
		}
	}
}

func equalVariants(got []Variant, want []Variant) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func equalRejected(got []Rejected, want []Rejected) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRewriteAcceptance(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		modelCands  []string
		modelErr    error
		maxVariants int
		maxTokens   int
		want        Result
	}{
		{
			name:        "table substitutions in order",
			query:       "怎么取消订单",
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"怎么撤销订单", SourceTable},
					{"怎么作废订单", SourceTable},
					{"怎么取消订购单", SourceTable},
				},
			},
		},
		{
			name:        "protected invoice word",
			query:       "没有发票怎么申请退款",
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"没有发票怎么申请退钱", SourceTable},
					{"没有发票怎么申请返款", SourceTable},
				},
			},
		},
		{
			name:        "protection stops at punctuation",
			query:       "不退款，申请发票",
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"不退款，申请收据", SourceTable},
				},
			},
		},
		{
			name:        "synonym already present is skipped",
			query:       "退款退钱到账",
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"返款退钱到账", SourceTable},
					{"退款退钱入账", SourceTable},
					{"退款退钱到款", SourceTable},
				},
			},
		},
		{
			name:  "model candidates filtered then table budget",
			query: "不支持退款的订单怎么申请",
			modelCands: []string{
				"不支持退款的订购单如何申请",
				"支持退款的订单怎么申请",
				"订单怎么申请退钱",
				"不支持退款的订单怎么申请",
				"不支持退款也没有理由的订单怎么申请啊啊啊啊啊啊啊",
			},
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"不支持退款的订购单如何申请", SourceModel},
				},
				Rejected: []Rejected{
					{"支持退款的订单怎么申请", ReasonNegationChanged},
					{"订单怎么申请退钱", ReasonLostProtected},
					{"不支持退款的订单怎么申请", ReasonDuplicate},
					{"不支持退款也没有理由的订单怎么申请啊啊啊啊啊啊啊", ReasonNegationChanged},
					{"不支持退款的订购单怎么申请", ReasonOverBudget},
				},
			},
		},
		{
			name:        "shorter table variant fits after longer skipped",
			query:       "运费怎么取消订单",
			maxVariants: 4,
			maxTokens:   8,
			want: Result{
				Variants: []Variant{
					{"邮费怎么取消订单", SourceTable},
				},
				Rejected: []Rejected{
					{"快递费怎么取消订单", ReasonOverBudget},
					{"运费怎么撤销订单", ReasonOverBudget},
					{"运费怎么作废订单", ReasonOverBudget},
					{"运费怎么取消订购单", ReasonOverBudget},
				},
			},
		},
		{
			name:        "model first then table, duplicates rejected",
			query:       "怎么取消订单",
			modelCands:  []string{"怎么撤销订单", "怎么撤销订单", "订单取消流程"},
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"怎么撤销订单", SourceModel},
					{"订单取消流程", SourceModel},
					{"怎么作废订单", SourceTable},
				},
				Rejected: []Rejected{
					{"怎么撤销订单", ReasonDuplicate},
					{"怎么撤销订单", ReasonDuplicate},
					{"怎么取消订购单", ReasonOverBudget},
				},
			},
		},
		{
			name:        "variant cap two",
			query:       "怎么取消订单",
			modelCands:  []string{"订单取消流程"},
			maxVariants: 2,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"订单取消流程", SourceModel},
					{"怎么撤销订单", SourceTable},
				},
				Rejected: []Rejected{
					{"怎么作废订单", ReasonOverBudget},
					{"怎么取消订购单", ReasonOverBudget},
				},
			},
		},
		{
			name:        "model error with two-character query",
			query:       "你好",
			modelErr:    errors.New("boom"),
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Fallback: FallbackModelError,
			},
		},
		{
			name:        "independent negation scopes and exact budget",
			query:       "不退款没有发票怎么取消订单",
			modelCands:  []string{"不退款没有发票如何取消订单", "不退款没有发票怎么撤销订单"},
			maxVariants: 5,
			maxTokens:   40,
			want: Result{
				Variants: []Variant{
					{"不退款没有发票怎么撤销订单", SourceModel},
					{"不退款没有发票怎么作废订单", SourceTable},
					{"不退款没有发票怎么取消订购单", SourceTable},
				},
				Rejected: []Rejected{
					{"不退款没有发票如何取消订单", ReasonLostProtected},
					{"不退款没有发票怎么撤销订单", ReasonDuplicate},
				},
			},
		},
		{
			name:        "candidate at exactly twice original length",
			query:       "怎么取消订单",
			modelCands:  []string{"怎么取消订单要多久到账的", "怎么取消订单要多久到账的啊"},
			maxVariants: 4,
			maxTokens:   30,
			want: Result{
				Variants: []Variant{
					{"怎么取消订单要多久到账的", SourceModel},
					{"怎么撤销订单", SourceTable},
					{"怎么作废订单", SourceTable},
				},
				Rejected: []Rejected{
					{"怎么取消订单要多久到账的啊", ReasonTooLong},
					{"怎么取消订购单", ReasonOverBudget},
				},
			},
		},
		{
			name:        "all substitutable words protected",
			query:       "非退款订单",
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Fallback: FallbackNoVariant,
			},
		},
		{
			name:        "alnum run counted one per four chars",
			query:       "订单A1B2C3D4E5怎么取消",
			maxVariants: 4,
			maxTokens:   15,
			want: Result{
				Variants: []Variant{
					{"订购单A1B2C3D4E5怎么取消", SourceTable},
				},
				Rejected: []Rejected{
					{"订单A1B2C3D4E5怎么撤销", ReasonOverBudget},
					{"订单A1B2C3D4E5怎么作废", ReasonOverBudget},
				},
			},
		},
		{
			name:        "model error discards candidates but keeps table",
			query:       "怎么取消订单",
			modelCands:  []string{"怎么撤销订单"},
			modelErr:    errors.New("boom"),
			maxVariants: 4,
			maxTokens:   20,
			want: Result{
				Variants: []Variant{
					{"怎么撤销订单", SourceTable},
					{"怎么作废订单", SourceTable},
					{"怎么取消订购单", SourceTable},
				},
				Fallback: FallbackModelError,
			},
		},
		{
			name:        "zero variant cap rejects everything",
			query:       "怎么取消订单",
			modelCands:  []string{"订单取消流程"},
			maxVariants: 0,
			maxTokens:   20,
			want: Result{
				Rejected: []Rejected{
					{"订单取消流程", ReasonOverBudget},
					{"怎么撤销订单", ReasonOverBudget},
					{"怎么作废订单", ReasonOverBudget},
					{"怎么取消订购单", ReasonOverBudget},
				},
				Fallback: FallbackNoVariant,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &stubModel{cands: tt.modelCands, err: tt.modelErr}
			g := newGuard(m)
			got, err := g.Rewrite(context.Background(), tt.query, tt.maxVariants, tt.maxTokens)
			if err != nil {
				t.Fatalf("Rewrite error: %v", err)
			}
			if !equalVariants(got.Variants, tt.want.Variants) {
				t.Errorf("Variants = %v, want %v", got.Variants, tt.want.Variants)
			}
			if !equalRejected(got.Rejected, tt.want.Rejected) {
				t.Errorf("Rejected = %v, want %v", got.Rejected, tt.want.Rejected)
			}
			if got.Fallback != tt.want.Fallback {
				t.Errorf("Fallback = %q, want %q", got.Fallback, tt.want.Fallback)
			}
		})
	}
}

func TestRewriteErrors(t *testing.T) {
	spy := &stubModel{}
	g := newGuard(spy)

	for _, q := range []string{"", "   ", "\t\n"} {
		_, err := g.Rewrite(context.Background(), q, 4, 20)
		if !errors.Is(err, ErrEmptyQuery) {
			t.Errorf("Rewrite(%q) error = %v, want ErrEmptyQuery", q, err)
		}
	}

	for _, limits := range [][2]int{{-1, 20}, {4, -1}} {
		_, err := g.Rewrite(context.Background(), "你好", limits[0], limits[1])
		if !errors.Is(err, ErrInvalidLimit) {
			t.Errorf("Rewrite(limits=%v) error = %v, want ErrInvalidLimit", limits, err)
		}
	}

	if spy.calls != 0 {
		t.Errorf("model called %d times on invalid input, want 0", spy.calls)
	}
}

func TestRewriteContextCanceled(t *testing.T) {
	spy := &stubModel{cands: []string{"订单取消流程"}}
	g := newGuard(spy)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := g.Rewrite(ctx, "怎么取消订单", 4, 20)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if spy.calls != 0 {
		t.Errorf("model called %d times with a canceled context, want 0", spy.calls)
	}
}

func TestEmptyQueryErrorMentionsQuery(t *testing.T) {
	g := newGuard(&stubModel{})
	_, err := g.Rewrite(context.Background(), "", 4, 20)
	if err == nil || !strings.Contains(err.Error(), "empty query") {
		t.Errorf("error = %v, want message containing %q", err, "empty query")
	}
}
