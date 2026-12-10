package target

import (
	"fmt"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
)

// FromSpec builds a storage target from the policy's spec. The spec holds
// secrets, so they never go into an error.
func FromSpec(spec *agentpb.TargetSpec) (Target, error) {
	switch s3, sftp := spec.GetS3(), spec.GetSftp(); {
	case spec.GetType() == config.TypeS3 && s3 != nil:
		return NewS3(S3Config{
			Name: spec.GetId(), Endpoint: s3.GetEndpoint(), Region: s3.GetRegion(), Bucket: s3.GetBucket(),
			Prefix: s3.GetPrefix(), AccessKey: s3.GetAccessKey(), SecretKey: s3.GetSecretKey(),
			PathStyle: s3.GetPathStyle(), Insecure: s3.GetInsecure(),
		})
	case spec.GetType() == config.TypeSFTP && sftp != nil:
		return NewSFTP(SFTPConfig{
			Name: spec.GetId(), Host: sftp.GetHost(), Port: int(sftp.GetPort()), User: sftp.GetUser(),
			Path: sftp.GetPath(), PrivateKey: sftp.GetPrivateKey(), HostKey: sftp.GetHostKey(),
		})
	}
	return nil, fmt.Errorf("target %s: type %q is not supported", spec.GetId(), spec.GetType())
}
