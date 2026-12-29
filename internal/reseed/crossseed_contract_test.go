package reseed

import (
	"testing"

	"github.com/ranfish/pt-forward/internal/adapter"
	"github.com/ranfish/pt-forward/internal/model"
)

// §59.838 编译期防线：ColaAdapter 声明官方 cross-seed 反查能力，必须真正
// 满足 model.CrossSeedHashMatcher 接口——防「声明与实现脱节被引擎类型
// 断言静默排除」（§59.543 同型防线）。
func TestCrossSeedHashMatcherContract(t *testing.T) {
	var _ model.CrossSeedHashMatcher = (&adapter.ColaAdapter{})
}
