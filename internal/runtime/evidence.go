package runtime

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

const maxEvidenceBytes = 64 << 10

// Objects are shared across retries. A duplicate creation is only successful
// if the bytes already there validate against the independently derived key.
func (s *Store) writeEvidence(ctx context.Context, kind, body string) error {
	ref := review.EvidenceAddress(kind, body)
	if ref == nil || ref.Bytes > maxEvidenceBytes {
		return fmt.Errorf("invalid %s evidence size", kind)
	}
	opts := minio.PutObjectOptions{ContentType: ref.MediaType, DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	_, err := s.Objects.PutObject(ctx, bucket, ref.ID, strings.NewReader(body), int64(ref.Bytes), opts)
	if err == nil {
		return nil
	}
	if minio.ToErrorResponse(err).Code != "PreconditionFailed" {
		return err
	}
	_, err = s.readEvidence(ctx, kind, ref)
	return err
}

func (s *Store) readEvidence(ctx context.Context, kind string, ref *review.EvidenceRef) (string, error) {
	if ref == nil || ref.Bytes <= 0 || ref.Bytes > maxEvidenceBytes || len(ref.Digest) != 64 || ref.ID != "evidence/"+kind+"/"+ref.Digest {
		return "", fmt.Errorf("invalid %s evidence", kind)
	}
	obj, err := s.Objects.GetObject(ctx, bucket, ref.ID, minio.GetObjectOptions{})
	if err != nil {
		return "", err
	}
	defer obj.Close()
	raw, err := io.ReadAll(io.LimitReader(obj, int64(ref.Bytes)+1))
	if err != nil {
		return "", err
	}
	actual := review.EvidenceAddress(kind, string(raw))
	if actual == nil || *actual != *ref {
		return "", fmt.Errorf("%s evidence mismatch", kind)
	}
	return string(raw), nil
}

// Resolve only references derived from the locked review snapshot. Graph
// values cannot select arbitrary objects. The UI retains its PostgreSQL copy.
func (s *Store) loadEvidence(ctx context.Context, r *review.Round, tests bool) error {
	patch := review.EvidenceAddress("patch", r.Patch)
	if patch == nil || patch.Digest != r.Digest {
		return fmt.Errorf("candidate digest mismatch")
	}
	var err error
	r.Patch, err = s.readEvidence(ctx, "patch", patch)
	if err != nil || !tests {
		return err
	}
	r.Tests, err = s.readEvidence(ctx, "tests", review.EvidenceAddress("tests", r.Tests))
	return err
}
