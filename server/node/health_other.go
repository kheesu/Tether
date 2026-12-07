//go:build !linux && !darwin && !windows

package node

import (
	"context"
	"runtime"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func readStaticInfo() hostStaticInfo {
	return hostStaticInfo{CPUCores: uint32(runtime.NumCPU())}
}

type platformHealth struct{}

func newPlatformHealth(string) *platformHealth { return &platformHealth{} }

func (*platformHealth) sample(context.Context, bool) (*nodev1.NodeHealth, *nodev1.NodeHealthDetail) {
	return &nodev1.NodeHealth{SampleTime: timestamppb.Now()}, nil
}
