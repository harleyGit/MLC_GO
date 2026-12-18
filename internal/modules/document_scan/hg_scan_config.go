package documentscan

import (
	wire "MLC_GO/internal/modules/document_scan/visionwire"
	iam "MLC_GO/internal/modules/iam"
	SQL "MLC_GO/internal/pkg/mysql/queries"
	"MLC_GO/internal/response/hgerrors"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"
)

// HGScanCloudEnabled 是独立的云端开关；Web 本地扫描不使用该值。
func HGScanCloudEnabled() bool { return os.Getenv("MLC_SCAN_ENABLED") == "true" }

// HGNewConfiguredScanService 从已配置的私有存储和 Worker 心跳组装服务；不自动启动或访问真实存储。
func HGNewConfiguredScanService(db *sql.DB) (*HGScanService, error) {
	assets, err := HGNewSeaweedScanAssets(HGScanS3Config{
		Endpoint: os.Getenv("MLC_SCAN_S3_ENDPOINT"), Region: os.Getenv("MLC_SCAN_S3_REGION"), Bucket: os.Getenv("MLC_SCAN_S3_BUCKET"),
		CAFile: os.Getenv("MLC_SCAN_S3_CA_FILE"),
		Write:  HGScanS3Identity{AccessKey: os.Getenv("MLC_SCAN_S3_WRITE_KEY"), SecretKey: os.Getenv("MLC_SCAN_S3_WRITE_SECRET")},
		Read:   HGScanS3Identity{AccessKey: os.Getenv("MLC_SCAN_S3_READ_KEY"), SecretKey: os.Getenv("MLC_SCAN_S3_READ_SECRET")},
		Delete: HGScanS3Identity{AccessKey: os.Getenv("MLC_SCAN_S3_DELETE_KEY"), SecretKey: os.Getenv("MLC_SCAN_S3_DELETE_SECRET")},
	})
	if err != nil {
		return nil, err
	}
	accepting := os.Getenv("MLC_SCAN_ACCEPTING") == "true"
	cv := os.Getenv("MLC_SCAN_CV") == "true"
	ocr := os.Getenv("MLC_SCAN_OCR") == "true"
	optionalFormats := map[string]bool{
		"image/heic": os.Getenv("MLC_SCAN_HEIF") == "true",
		"image/avif": os.Getenv("MLC_SCAN_AVIF") == "true",
		"image/tiff": os.Getenv("MLC_SCAN_TIFF") == "true",
	}
	admission := func(ctx context.Context, _ string, job *HGScanJobSpec, mime string) error {
		if !accepting {
			return hgerrors.HGCommonUnavailable
		}
		if enabled, optional := optionalFormats[mime]; optional && !enabled {
			return hgerrors.HGMediaTypeUnsupported
		}
		renderPipeline := ""
		if job != nil && job.Pipeline == wire.HGCVPipeline {
			if !cv {
				return hgerrors.HGCommonUnavailable
			}
			renderPipeline = job.Pipeline
		}
		var status []byte
		if err := db.QueryRowContext(ctx, SQL.HGScanWorkerAliveSQL, wire.HGPipeline, renderPipeline, renderPipeline).Scan(&status); err != nil {
			return hgerrors.Wrap(hgerrors.HGCommonUnavailable, err)
		}
		var caps wire.HGCapabilities
		if json.Unmarshal(status, &caps) != nil || caps.OpenCV != wire.HGOpenCVVersion || caps.Pipeline != wire.HGPipeline {
			return hgerrors.HGCommonUnavailable
		}
		if renderPipeline != "" && caps.RenderPipeline != renderPipeline {
			return hgerrors.HGCommonUnavailable
		}
		if mime != "" && !slices.Contains(caps.MIMEs, mime) {
			return hgerrors.HGMediaTypeUnsupported
		}
		if job != nil && job.Output != nil && job.Output.OCR != nil && *job.Output.OCR && (!ocr || !caps.OCR) {
			return hgerrors.HGCommonUnavailable
		}
		return nil
	}
	return HGNewScanService(db, assets, admission)
}

// HGNewConfiguredScanModule 同时确认迁移、私有存储配置和 IAM 适配器；未开云端时返回 nil。
func HGNewConfiguredScanModule(ctx context.Context, db *sql.DB) (*HGScanModule, error) {
	if !HGScanCloudEnabled() {
		return nil, nil
	}
	if db == nil {
		return nil, errors.New("扫描数据库未配置")
	}
	var permissions int
	if err := db.QueryRowContext(ctx, SQL.HGScanSchemaSQL).Scan(&permissions); err != nil || permissions != 3 {
		return nil, errors.New("扫描 MySQL 或 IAM 目录迁移未就绪")
	}
	service, err := HGNewConfiguredScanService(db)
	if err != nil {
		return nil, err
	}
	return HGNewScanModule(service, hgScanIAM{service: iam.NewHGService(iam.NewHGRepository(db))}), nil
}

type hgScanIAM struct {
	service *iam.HGService // 复用 IAM 历史和全局角色判断；本人对象归属由扫描存储层查证。
}

func (a hgScanIAM) HasAssetPermission(ctx context.Context, owner, permission string) (bool, error) {
	decision, err := a.service.Authorize(ctx, owner, permission, iam.HGResource{ScopeType: "global"})
	return decision.Allowed, err
}
