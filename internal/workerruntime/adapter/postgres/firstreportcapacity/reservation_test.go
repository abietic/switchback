package firstreportcapacity

import (
	"math"
	"testing"
	"time"

	"github.com/abietic/switchback/internal/platform/config"
	"github.com/abietic/switchback/internal/workerruntime/application"
)

func TestCapacityUsesFloorEightyPercentForEachDimension(t *testing.T) {
	profile, ok := config.ProductionProfileRegistry().RuntimeResource(config.LocalStandardV1)
	if !ok {
		t.Fatal("missing fixed resource profile")
	}
	exact := application.FirstReportCapacityEvidence{
		EngineID: "isolated-engine-1", ObservedAt: time.Now().UTC(),
		AvailableNanoCPUs: 2_500_000_000, AvailableMemoryBytes: 5 << 30, AvailableStorageBytes: 25 << 29,
	}
	if !fits(&exact, profile, config.DeepSeekFirstReportV1, 1) {
		t.Fatal("runtime profile must fit at each exact 80% boundary")
	}
	for _, dimension := range []struct {
		name   string
		reduce func(*application.FirstReportCapacityEvidence)
	}{
		{"cpu", func(sample *application.FirstReportCapacityEvidence) { sample.AvailableNanoCPUs-- }},
		{"memory", func(sample *application.FirstReportCapacityEvidence) { sample.AvailableMemoryBytes-- }},
		{"disk", func(sample *application.FirstReportCapacityEvidence) { sample.AvailableStorageBytes-- }},
	} {
		t.Run(dimension.name, func(t *testing.T) {
			sample := exact
			dimension.reduce(&sample)
			if fits(&sample, profile, config.DeepSeekFirstReportV1, 1) {
				t.Fatal("insufficient capacity was accepted")
			}
		})
	}
	if fits(nil, profile, config.DeepSeekFirstReportV1, 1) {
		t.Fatal("missing Engine evidence must fail closed")
	}
	if fits(&exact, profile, config.CodexSubscriptionV1, 1) {
		t.Fatal("native admission must reserve both processes")
	}
	exact.AvailableNanoCPUs += config.NativeHolderNanoCPUs * 5 / 4
	exact.AvailableMemoryBytes += config.NativeHolderMemoryBytes * 5 / 4
	if !fits(&exact, profile, config.CodexSubscriptionV1, 1) {
		t.Fatal("native admission rejected the combined resource boundary")
	}
	if fourFifths(math.MaxInt64) != 7_378_697_629_483_820_645 {
		t.Fatal("capacity computation overflowed")
	}
}

func TestTwoSubscriptionWorkersAndHoldersMustFitTogether(t *testing.T) {
	profile, _ := config.ProductionProfileRegistry().RuntimeResource(config.LocalStandardV1)
	exact := application.FirstReportCapacityEvidence{EngineID: "engine", ObservedAt: time.Now(),
		AvailableNanoCPUs: 6_250_000_000, AvailableMemoryBytes: (9 << 30) * 5 / 4, AvailableStorageBytes: 25 << 30}
	if !fits(&exact, profile, config.CodexSubscriptionV1, 2) {
		t.Fatal("combined exact resource boundary should fit")
	}
	for _, dimension := range []func(*application.FirstReportCapacityEvidence){
		func(v *application.FirstReportCapacityEvidence) { v.AvailableNanoCPUs-- },
		func(v *application.FirstReportCapacityEvidence) { v.AvailableMemoryBytes-- },
		func(v *application.FirstReportCapacityEvidence) { v.AvailableStorageBytes-- },
	} {
		reduced := exact
		dimension(&reduced)
		if fits(&reduced, profile, config.CodexSubscriptionV1, 2) {
			t.Fatal("overcommitted subscription resources")
		}
	}
}
