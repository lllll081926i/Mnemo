package s3

import (
	"context"
	"errors"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"io"
	"mnemo-go/internal/drive"
	"sort"
)

func (d *Driver) ListVersions(ctx context.Context, c drive.Context, id string) ([]drive.FileVersion, error) {
	cc, err := connOf(c)
	if err != nil {
		return nil, err
	}
	key := cc.keyOf(id)
	pages := s3.NewListObjectVersionsPaginator(cc.client, &s3.ListObjectVersionsInput{Bucket: aws.String(cc.bucket), Prefix: aws.String(key)})
	var result []drive.FileVersion
	seen := map[[2]string]bool{}
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, v := range page.Versions {
			if aws.ToString(v.Key) != key {
				continue
			}
			if v.Size == nil || v.LastModified == nil || v.VersionId == nil {
				return nil, errors.New("S3 未返回完整的版本记录")
			}
			result = append(result, drive.FileVersion{ID: *v.VersionId, Size: *v.Size, Modified: v.LastModified.Unix(), Current: aws.ToBool(v.IsLatest)})
		}
		for _, v := range page.DeleteMarkers {
			if aws.ToString(v.Key) != key {
				continue
			}
			if v.VersionId == nil || v.LastModified == nil {
				return nil, errors.New("S3 删除标记不完整")
			}
			result = append(result, drive.FileVersion{ID: *v.VersionId, Modified: v.LastModified.Unix(), Current: aws.ToBool(v.IsLatest), Deleted: true})
		}
		if aws.ToBool(page.IsTruncated) && aws.ToString(page.NextKeyMarker) == "" {
			return nil, errors.New("S3 版本分页缺少对象键")
		}
		if !aws.ToBool(page.IsTruncated) || aws.ToString(page.NextKeyMarker) != key {
			break
		}
		marker := [2]string{key, aws.ToString(page.NextVersionIdMarker)}
		if marker[1] == "" || seen[marker] {
			return nil, errors.New("S3 版本分页标记无效")
		}
		seen[marker] = true
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Modified > result[j].Modified })
	return result, nil
}

func (d *Driver) WriteVersion(ctx context.Context, c drive.Context, id, version string, out io.Writer) error {
	cc, err := connOf(c)
	if err != nil {
		return err
	}
	obj, err := cc.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(cc.bucket), Key: aws.String(cc.keyOf(id)), VersionId: aws.String(version)})
	if err != nil {
		return err
	}
	defer obj.Body.Close()
	if aws.ToString(obj.VersionId) != version {
		return errors.New("S3 返回的对象版本不匹配")
	}
	_, err = io.Copy(out, obj.Body)
	return err
}
