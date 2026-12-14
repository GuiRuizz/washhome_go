package services

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"strings"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/storage"
	"gorm.io/gorm"
)

const maxProductImages = 12

func productImageKey(productID, name string) string {
	return "products/" + productID + "/" + name
}

// scoped limits a query on products to what the scope may manage.
func (sc StoreScope) scoped(q *gorm.DB) *gorm.DB {
	if sc.Admin {
		return q
	}
	return q.Where("products.seller_id = ?", sc.SellerID)
}

// ManagedProducts lists products for the admin or sponsor panel.
func (s *StoreService) ManagedProducts(ctx context.Context, sc StoreScope, f ProductQuery) ([]models.Product, int64, error) {
	if !sc.Admin {
		f.SellerID = ""
	}
	base := sc.scoped(s.db.WithContext(ctx).Model(&models.Product{}))
	return s.findProducts(ctx, base, f)
}

// ManagedProduct loads one product the scope may manage. Other sellers'
// products answer 404, so ids can't be probed.
func (s *StoreService) ManagedProduct(ctx context.Context, sc StoreScope, id string) (*models.Product, error) {
	var p models.Product
	err := sc.scoped(s.db.WithContext(ctx).Model(&models.Product{})).
		Preload("Seller").Preload("Category").First(&p, "products.id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("produto não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &p, nil
}

func (s *StoreService) logChange(tx *gorm.DB, productID, actorID, action string, changes map[string]any) error {
	return tx.Create(&models.ProductChange{ProductID: productID, ActorID: actorID, Action: action, Changes: changes}).Error
}

// CreateProduct adds a product. Sponsors create drafts of their own seller;
// admins choose the seller (Wash Home by default).
func (s *StoreService) CreateProduct(ctx context.Context, sc StoreScope, in dto.ProductInput) (*models.Product, error) {
	if in.Name == nil || in.SKU == nil || in.CategoryID == nil || in.PriceCents == nil {
		return nil, httpx.ValidationError("informe nome, código (SKU), categoria e preço")
	}
	p := models.Product{SellerID: sc.SellerID, Status: models.ProductDraft}
	if sc.Admin {
		p.SellerID = models.PlatformSellerID
		if in.SellerID != nil && *in.SellerID != "" {
			p.SellerID = *in.SellerID
		}
	}
	var seller models.Seller
	if err := s.db.WithContext(ctx).First(&seller, "id = ?", p.SellerID).Error; err != nil {
		return nil, httpx.ValidationError("vendedor não encontrado")
	}
	if _, err := s.applyProductInput(ctx, sc, &p, in); err != nil {
		return nil, err
	}
	p.Slug = uniqueSlug(p.Name)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		return s.logChange(tx, p.ID, sc.UserID, "created", map[string]any{"name": p.Name, "priceCents": p.PriceCents, "stock": p.Stock})
	})
	if err != nil {
		return nil, uniqueSKUError(err)
	}
	return s.ManagedProduct(ctx, sc, p.ID)
}

func uniqueSKUError(err error) error {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
		return httpx.Conflict("já existe um produto com este código (SKU) para este vendedor")
	}
	return httpx.Internal(err)
}

// applyProductInput copies the input onto p and returns what changed.
func (s *StoreService) applyProductInput(ctx context.Context, sc StoreScope, p *models.Product, in dto.ProductInput) (map[string]any, error) {
	changes := map[string]any{}
	setStr := func(field string, dst *string, src *string) {
		if src == nil {
			return
		}
		v := strings.TrimSpace(*src)
		if v != *dst {
			changes[field] = map[string]any{"from": *dst, "to": v}
			*dst = v
		}
	}
	setStr("name", &p.Name, in.Name)
	setStr("sku", &p.SKU, in.SKU)
	setStr("summary", &p.Summary, in.Summary)
	setStr("description", &p.Description, in.Description)
	setStr("brand", &p.Brand, in.Brand)
	if in.SKU != nil && p.SKU == "" {
		return nil, httpx.ValidationError("informe o código (SKU)")
	}
	if in.Name != nil && len([]rune(p.Name)) < 3 {
		return nil, httpx.ValidationError("o nome precisa ter ao menos 3 caracteres")
	}
	if in.CategoryID != nil && *in.CategoryID != p.CategoryID {
		var cat models.ProductCategory
		if err := s.db.WithContext(ctx).First(&cat, "id = ?", *in.CategoryID).Error; err != nil {
			return nil, httpx.ValidationError("categoria não encontrada")
		}
		changes["categoryId"] = map[string]any{"from": p.CategoryID, "to": cat.ID}
		p.CategoryID = cat.ID
	}
	if in.PriceCents != nil && *in.PriceCents != p.PriceCents {
		changes["priceCents"] = map[string]any{"from": p.PriceCents, "to": *in.PriceCents}
		p.PriceCents = *in.PriceCents
	}
	if in.CompareAtPriceCents != nil && *in.CompareAtPriceCents != p.CompareAtPriceCents {
		changes["compareAtPriceCents"] = map[string]any{"from": p.CompareAtPriceCents, "to": *in.CompareAtPriceCents}
		p.CompareAtPriceCents = *in.CompareAtPriceCents
	}
	if p.CompareAtPriceCents != 0 && p.CompareAtPriceCents <= p.PriceCents {
		return nil, httpx.ValidationError("o preço \"de\" precisa ser maior que o preço de venda")
	}
	if in.Stock != nil && *in.Stock != p.Stock {
		changes["stock"] = map[string]any{"from": p.Stock, "to": *in.Stock}
		p.Stock = *in.Stock
	}
	if in.Specs != nil {
		specs := make([]models.ProductSpec, 0, len(*in.Specs))
		for _, sp := range *in.Specs {
			if l, v := strings.TrimSpace(sp.Label), strings.TrimSpace(sp.Value); l != "" && v != "" {
				specs = append(specs, models.ProductSpec{Label: l, Value: v})
			}
		}
		changes["specs"] = len(specs)
		p.Specs = specs
	}
	if sc.Admin {
		if in.Featured != nil && *in.Featured != p.Featured {
			changes["featured"] = *in.Featured
			p.Featured = *in.Featured
		}
		if in.Sponsored != nil && *in.Sponsored != p.Sponsored {
			changes["sponsored"] = *in.Sponsored
			p.Sponsored = *in.Sponsored
		}
		if in.SellerID != nil && *in.SellerID != "" && *in.SellerID != p.SellerID && p.ID != "" {
			var seller models.Seller
			if err := s.db.WithContext(ctx).First(&seller, "id = ?", *in.SellerID).Error; err != nil {
				return nil, httpx.ValidationError("vendedor não encontrado")
			}
			changes["sellerId"] = map[string]any{"from": p.SellerID, "to": seller.ID}
			p.SellerID = seller.ID
		}
	}
	return changes, nil
}

func (s *StoreService) UpdateProduct(ctx context.Context, sc StoreScope, id string, in dto.ProductInput) (*models.Product, error) {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	changes, err := s.applyProductInput(ctx, sc, p, in)
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return p, nil
	}
	p.Seller, p.Category = nil, nil
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(p).Error; err != nil {
			return err
		}
		return s.logChange(tx, p.ID, sc.UserID, "updated", changes)
	})
	if err != nil {
		return nil, uniqueSKUError(err)
	}
	return s.ManagedProduct(ctx, sc, id)
}

// SetProductStatus moves a product through draft → pending_review →
// published → inactive. Only admins publish a product for the first time;
// sponsors may switch an approved product between published and inactive.
func (s *StoreService) SetProductStatus(ctx context.Context, sc StoreScope, id string, status models.ProductStatus) (*models.Product, error) {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if p.Status == status {
		return p, nil
	}
	if !sc.Admin && status == models.ProductPublished && p.ApprovedAt == nil {
		return nil, httpx.Forbidden("o produto precisa ser aprovado pela Wash Home antes de ser publicado; envie para análise")
	}
	if status == models.ProductPublished && p.PriceCents <= 0 {
		return nil, httpx.ValidationError("defina um preço antes de publicar")
	}
	now := time.Now()
	updates := map[string]any{"status": status}
	if status == models.ProductPublished {
		if p.ApprovedAt == nil {
			updates["approved_at"] = now
		}
		updates["published_at"] = now
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Product{}).Where("id = ?", p.ID).Updates(updates).Error; err != nil {
			return err
		}
		return s.logChange(tx, p.ID, sc.UserID, "status", map[string]any{"from": p.Status, "to": status})
	})
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return s.ManagedProduct(ctx, sc, id)
}

func (s *StoreService) DeleteProduct(ctx context.Context, sc StoreScope, id string) error {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&models.Product{}, "id = ?", p.ID).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&models.CartItem{}).Error; err != nil {
			return err
		}
		return s.logChange(tx, p.ID, sc.UserID, "deleted", map[string]any{"name": p.Name})
	})
}

// AddProductImages stores new images after the existing ones.
func (s *StoreService) AddProductImages(ctx context.Context, sc StoreScope, id string, files []*multipart.FileHeader) (*models.Product, error) {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, httpx.ValidationError("envie ao menos uma imagem")
	}
	if len(p.Images)+len(files) > maxProductImages {
		return nil, httpx.ValidationError(fmt.Sprintf("cada produto pode ter até %d imagens", maxProductImages))
	}
	checked := make([]*photo, 0, len(files))
	for _, f := range files {
		ph, err := readPhoto(f)
		if err != nil {
			return nil, err
		}
		checked = append(checked, ph)
	}
	added := []string{}
	for _, ph := range checked {
		name := randomName() + ph.ext
		if err := ph.put(ctx, s.store, productImageKey(p.ID, name)); err != nil {
			s.removeImages(p.ID, added)
			return nil, err
		}
		added = append(added, name)
	}
	images := append(append([]string{}, p.Images...), added...)
	if err := s.saveImages(ctx, sc, p, images, "images_added", map[string]any{"added": len(added)}); err != nil {
		s.removeImages(p.ID, added)
		return nil, err
	}
	return s.ManagedProduct(ctx, sc, id)
}

func (s *StoreService) DeleteProductImage(ctx context.Context, sc StoreScope, id string, index int) (*models.Product, error) {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(p.Images) {
		return nil, httpx.NotFound("imagem não encontrada")
	}
	removed := p.Images[index]
	images := append(append([]string{}, p.Images[:index]...), p.Images[index+1:]...)
	if err := s.saveImages(ctx, sc, p, images, "image_removed", map[string]any{"index": index}); err != nil {
		return nil, err
	}
	s.removeImages(p.ID, []string{removed})
	return s.ManagedProduct(ctx, sc, id)
}

// ReorderProductImages sets a new order; the first image is the cover.
func (s *StoreService) ReorderProductImages(ctx context.Context, sc StoreScope, id string, order []int) (*models.Product, error) {
	p, err := s.ManagedProduct(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if len(order) != len(p.Images) {
		return nil, httpx.ValidationError("informe a nova posição de todas as imagens")
	}
	seen := map[int]bool{}
	images := make([]string, 0, len(order))
	for _, i := range order {
		if i < 0 || i >= len(p.Images) || seen[i] {
			return nil, httpx.ValidationError("ordem de imagens inválida")
		}
		seen[i] = true
		images = append(images, p.Images[i])
	}
	if err := s.saveImages(ctx, sc, p, images, "images_reordered", nil); err != nil {
		return nil, err
	}
	return s.ManagedProduct(ctx, sc, id)
}

func (s *StoreService) saveImages(ctx context.Context, sc StoreScope, p *models.Product, images []string, action string, changes map[string]any) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A struct update, so the JSON serializer of Images applies.
		if err := tx.Model(&models.Product{ID: p.ID}).Select("Images").Updates(&models.Product{Images: images}).Error; err != nil {
			return httpx.Internal(err)
		}
		return s.logChange(tx, p.ID, sc.UserID, action, changes)
	})
}

func (s *StoreService) removeImages(productID string, names []string) {
	for _, name := range names {
		if err := s.store.Delete(context.Background(), productImageKey(productID, name)); err != nil {
			slogWarnImage(productID, name, err)
		}
	}
}

// ProductImage opens a product image for the public media route.
func (s *StoreService) ProductImage(ctx context.Context, productID, file string) (*storage.Object, error) {
	obj, err := s.store.Get(ctx, productImageKey(productID, file))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, httpx.NotFound("imagem não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	return obj, nil
}

// ProductHistory lists the changes of a product, newest first.
func (s *StoreService) ProductHistory(ctx context.Context, sc StoreScope, id string) ([]models.ProductChange, error) {
	if _, err := s.ManagedProduct(ctx, sc, id); err != nil {
		return nil, err
	}
	var list []models.ProductChange
	err := s.db.WithContext(ctx).Preload("Actor").Where("product_id = ?", id).
		Order("created_at DESC").Limit(100).Find(&list).Error
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return list, nil
}
