package media

import (
	"path"
	"strings"
	"testing"
)

func TestHGMediaObjectKey(t *testing.T) {
	hgOriginal := HGImageKeyFromFileName("product_sku", "0.png")
	if hgOriginal != "ps/202601/21/0.png" {
		t.Fatalf("年月或 CRC32 分片不符：%s", hgOriginal)
	}
	hgVariant, hgErr := HGProductVariantKey(hgOriginal, 640)
	if hgErr != nil || hgVariant != "ps/202601/21/0_w640.jpg" || !HGProductVariantKeyValid(hgVariant) {
		t.Fatalf("商品派生键不合法：%s，%v", hgVariant, hgErr)
	}
	for _, hgKey := range []string{"ps/202602/21/0.png", "ps/202601/22/0.png", "/ps/202601/21/0.png", "ps/202601/21/0_w640.jpg"} {
		if HGImageKeyValid("product_sku", hgKey) {
			t.Fatalf("通过了非规范原图键：%s", hgKey)
		}
	}
	hgGenerator, hgErr := HGNewMediaKeyGenerator(13)
	if hgErr != nil {
		t.Fatal(hgErr)
	}
	for hgPurpose, hgScene := range hgMediaScenes {
		hgKey, hgErr := hgGenerator.Generate(hgPurpose, "image/jpeg")
		if hgErr != nil || !strings.HasPrefix(hgKey.ObjectKey, hgScene+"/") ||
			len(hgKey.FileName) > 15 || hgKey.FileName != hgKey.AssetID+".jpg" ||
			hgKey.FileName != path.Base(hgKey.ObjectKey) || !HGImageKeyValid(hgPurpose, hgKey.ObjectKey) {
			t.Fatalf("%s：%+v，%v", hgPurpose, hgKey, hgErr)
		}
	}
	if _, hgErr = hgGenerator.Generate("../ps", "image/jpeg"); hgErr == nil {
		t.Fatal("接受了非法图片用途")
	}
	if _, hgErr = hgGenerator.Generate("product_sku", "text/html"); hgErr == nil {
		t.Fatal("接受了非法图片 MIME")
	}
}
