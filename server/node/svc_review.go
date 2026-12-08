package node

import (
	"context"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// The Connect handlers of ReviewService. They only translate requests; the
// behavior lives in review.

type reviewService struct{ n *Node }

func (s reviewService) GetReview(ctx context.Context, req *nodev1.GetReviewRequest) (*nodev1.GetReviewResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	rev, err := s.n.review.GetReview(ctx, req.Workspace, dir)
	if err != nil {
		return nil, err
	}
	return &nodev1.GetReviewResponse{Review: rev}, nil
}

func (s reviewService) GetReviewFile(ctx context.Context, req *nodev1.GetReviewFileRequest) (*nodev1.GetReviewFileResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	return s.n.review.GetReviewFile(ctx, req.Workspace, dir, req.Path)
}

func (s reviewService) AcceptFiles(ctx context.Context, req *nodev1.AcceptFilesRequest) (*nodev1.AcceptFilesResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	rev, err := s.n.review.AcceptFiles(ctx, req.Workspace, dir, req.Paths)
	if err != nil {
		return nil, err
	}
	return &nodev1.AcceptFilesResponse{Review: rev}, nil
}

func (s reviewService) RejectFiles(ctx context.Context, req *nodev1.RejectFilesRequest) (*nodev1.RejectFilesResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	rev, err := s.n.review.RejectFiles(ctx, req.Workspace, dir, req.Paths)
	if err != nil {
		return nil, err
	}
	fileIndex.Invalidate(ctx, dir)
	return &nodev1.RejectFilesResponse{Review: rev}, nil
}

func (s reviewService) SetReviewBase(ctx context.Context, req *nodev1.SetReviewBaseRequest) (*nodev1.SetReviewBaseResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	return s.n.review.SetReviewBase(ctx, req.Workspace, dir, req.Path, req.BaseText, req.ExpectedBaseSha256)
}

func (s reviewService) ResetReview(ctx context.Context, req *nodev1.ResetReviewRequest) (*nodev1.ResetReviewResponse, error) {
	ctx, dir, err := s.n.workspaces.At(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	rev, err := s.n.review.ResetReview(ctx, req.Workspace, dir)
	if err != nil {
		return nil, err
	}
	return &nodev1.ResetReviewResponse{Review: rev}, nil
}
