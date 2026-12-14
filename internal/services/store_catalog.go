package services

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/storage"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
)

// StoreService runs the marketplace: catalog, cart, checkout, the admin store
// panel and the sponsor panel. Access is decided by a StoreScope, never by the
// caller passing a seller id.
type StoreService struct {
	db       *gorm.DB
	store    storage.Store
	payments *PaymentService
}

func NewStoreService(db *gorm.DB, store storage.Store, payments *PaymentService) *StoreService {
	s := &StoreService{db: db, store: store, payments: payments}
	payments.OnStoreIntent(s.applyIntent)
	return s
}

// StoreScope is who is managing the store: an admin (everything) or a
// sponsor (only its seller's products and sales).
type StoreScope struct {
	UserID   string
	Admin    bool
	SellerID string
}

// SponsorScope resolves the seller a sponsor user manages.
func (s *StoreService) SponsorScope(ctx context.Context, userID string) (StoreScope, *models.Seller, error) {
	var member models.SellerMember
	if err := s.db.WithContext(ctx).First(&member, "user_id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return StoreScope{}, nil, httpx.Forbidden("sua conta não está vinculada a um patrocinador")
		}
		return StoreScope{}, nil, httpx.Internal(err)
	}
	var seller models.Seller
	if err := s.db.WithContext(ctx).First(&seller, "id = ?", member.SellerID).Error; err != nil {
		return StoreScope{}, nil, httpx.Internal(err)
	}
	if seller.Status != models.SellerActive {
		return StoreScope{}, nil, httpx.Forbidden("a conta deste patrocinador está suspensa; fale com o suporte")
	}
	return StoreScope{UserID: userID, SellerID: seller.ID}, &seller, nil
}

// ---- Slugs ----

func slugify(text string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(text)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue // accents
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 80 {
		out = strings.Trim(out[:80], "-")
	}
	if out == "" {
		out = "item"
	}
	return out
}

// uniqueSlug appends a short random suffix so names can repeat.
func uniqueSlug(text string) string {
	return slugify(text) + "-" + randomName()[:6]
}

// ---- Categories ----

// Categories returns the category tree; inactive ones only when all is true.
func (s *StoreService) Categories(ctx context.Context, all bool) ([]dto.Category, error) {
	var list []models.ProductCategory
	q := s.db.WithContext(ctx).Order("position ASC, name ASC")
	if !all {
		q = q.Where("active = ?", true)
	}
	if err := q.Find(&list).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	roots := []dto.Category{}
	children := map[string][]dto.Category{}
	for _, c := range list {
		if c.ParentID == nil {
			roots = append(roots, dto.FromCategory(c))
		} else {
			children[*c.ParentID] = append(children[*c.ParentID], dto.FromCategory(c))
		}
	}
	for i := range roots {
		roots[i].Children = children[roots[i].ID]
	}
	return roots, nil
}

func (s *StoreService) SaveCategory(ctx context.Context, id string, in dto.CategoryInput) (*models.ProductCategory, error) {
	var cat models.ProductCategory
	if id != "" {
		if err := s.db.WithContext(ctx).First(&cat, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, httpx.NotFound("categoria não encontrada")
			}
			return nil, httpx.Internal(err)
		}
	} else if in.Name == nil {
		return nil, httpx.ValidationError("informe o nome da categoria")
	} else {
		cat.Active = true
	}
	if in.Name != nil {
		cat.Name = strings.TrimSpace(*in.Name)
		if id == "" {
			cat.Slug = slugify(cat.Name)
			var taken int64
			s.db.WithContext(ctx).Model(&models.ProductCategory{}).Where("slug = ?", cat.Slug).Count(&taken)
			if taken > 0 {
				cat.Slug = uniqueSlug(cat.Name)
			}
		}
	}
	if in.ParentID != nil {
		parent := strings.TrimSpace(*in.ParentID)
		if parent == "" {
			cat.ParentID = nil
		} else {
			if parent == cat.ID {
				return nil, httpx.ValidationError("uma categoria não pode ser subcategoria dela mesma")
			}
			var p models.ProductCategory
			if err := s.db.WithContext(ctx).First(&p, "id = ?", parent).Error; err != nil {
				return nil, httpx.ValidationError("categoria principal não encontrada")
			}
			if p.ParentID != nil {
				return nil, httpx.ValidationError("subcategorias não podem ter outras subcategorias")
			}
			if id != "" {
				var kids int64
				s.db.WithContext(ctx).Model(&models.ProductCategory{}).Where("parent_id = ?", cat.ID).Count(&kids)
				if kids > 0 {
					return nil, httpx.ValidationError("esta categoria tem subcategorias e não pode virar subcategoria")
				}
			}
			cat.ParentID = &p.ID
		}
	}
	if in.Position != nil {
		cat.Position = *in.Position
	}
	if in.Active != nil {
		cat.Active = *in.Active
	}
	if err := s.db.WithContext(ctx).Save(&cat).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return &cat, nil
}

func (s *StoreService) DeleteCategory(ctx context.Context, id string) error {
	var used int64
	if err := s.db.WithContext(ctx).Model(&models.Product{}).
		Where("category_id = ? OR category_id IN (?)", id,
			s.db.Model(&models.ProductCategory{}).Select("id").Where("parent_id = ?", id)).
		Count(&used).Error; err != nil {
		return httpx.Internal(err)
	}
	if used > 0 {
		return httpx.Conflict("há produtos nesta categoria; mova-os ou desative a categoria")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("parent_id = ?", id).Delete(&models.ProductCategory{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&models.ProductCategory{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return httpx.NotFound("categoria não encontrada")
		}
		return nil
	})
}

// categoryIDs returns the category and its subcategories.
func (s *StoreService) categoryIDs(ctx context.Context, slugOrID string) ([]string, error) {
	var cat models.ProductCategory
	if err := s.db.WithContext(ctx).Where("slug = ? OR id = ?", slugOrID, slugOrID).First(&cat).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("categoria não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	ids := []string{cat.ID}
	var kids []string
	s.db.WithContext(ctx).Model(&models.ProductCategory{}).Where("parent_id = ?", cat.ID).Pluck("id", &kids)
	return append(ids, kids...), nil
}

// ---- Catalog search ----

type ProductQuery struct {
	Text     string
	Category string
	Brands   []string
	MinPrice int64
	MaxPrice int64
	InStock  bool
	// Sort: relevance (default), price_asc, price_desc, best_selling, newest.
	Sort     string
	Page     int
	PageSize int
	// Management filters (panels only).
	Status   string
	SellerID string
}

func likePattern(text string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.ToLower(strings.TrimSpace(text))) + "%"
}

// publicProducts is what buyers can see: published, from active sellers.
func (s *StoreService) publicProducts(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&models.Product{}).
		Joins("JOIN sellers ON sellers.id = products.seller_id AND sellers.status = ?", models.SellerActive).
		Where("products.status = ?", models.ProductPublished)
}

// applyFilters adds the search filters; skipBrand/skipPrice leave one out to
// compute the facets of the others.
func (s *StoreService) applyFilters(ctx context.Context, q *gorm.DB, f ProductQuery, skipBrand, skipPrice bool) (*gorm.DB, error) {
	if text := strings.TrimSpace(f.Text); text != "" {
		p := likePattern(text)
		q = q.Where(`(LOWER(products.name) LIKE ? ESCAPE '\' OR LOWER(products.summary) LIKE ? ESCAPE '\' OR LOWER(products.description) LIKE ? ESCAPE '\' OR LOWER(products.sku) LIKE ? ESCAPE '\' OR LOWER(products.brand) LIKE ? ESCAPE '\')`, p, p, p, p, p)
	}
	if f.Category != "" {
		ids, err := s.categoryIDs(ctx, f.Category)
		if err != nil {
			return nil, err
		}
		q = q.Where("products.category_id IN ?", ids)
	}
	if !skipBrand && len(f.Brands) > 0 {
		q = q.Where("products.brand IN ?", f.Brands)
	}
	if !skipPrice {
		if f.MinPrice > 0 {
			q = q.Where("products.price_cents >= ?", f.MinPrice)
		}
		if f.MaxPrice > 0 {
			q = q.Where("products.price_cents <= ?", f.MaxPrice)
		}
	}
	if f.InStock {
		q = q.Where("products.stock > 0")
	}
	if f.Status != "" {
		q = q.Where("products.status = ?", f.Status)
	}
	if f.SellerID != "" {
		q = q.Where("products.seller_id = ?", f.SellerID)
	}
	return q, nil
}

func orderProducts(q *gorm.DB, sort string) *gorm.DB {
	switch sort {
	case "price_asc":
		return q.Order("products.price_cents ASC, products.id")
	case "price_desc":
		return q.Order("products.price_cents DESC, products.id")
	case "best_selling":
		return q.Order("products.sold_count DESC, products.created_at DESC, products.id")
	case "newest":
		return q.Order("products.created_at DESC, products.id")
	default:
		// Sponsored first, then featured, then what sells.
		return q.Order("products.sponsored DESC, products.featured DESC, products.sold_count DESC, products.created_at DESC, products.id")
	}
}

func clampPage(f *ProductQuery) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 24
	}
	if f.PageSize > 60 {
		f.PageSize = 60
	}
}

// SearchProducts lists published products for buyers.
func (s *StoreService) SearchProducts(ctx context.Context, f ProductQuery) ([]models.Product, int64, error) {
	f.Status, f.SellerID = "", ""
	return s.findProducts(ctx, s.publicProducts(ctx), f)
}

func (s *StoreService) findProducts(ctx context.Context, base *gorm.DB, f ProductQuery) ([]models.Product, int64, error) {
	clampPage(&f)
	q, err := s.applyFilters(ctx, base, f, false, false)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, httpx.Internal(err)
	}
	var list []models.Product
	err = orderProducts(q, f.Sort).Select("products.*").
		Preload("Seller").Preload("Category").
		Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).
		Find(&list).Error
	if err != nil {
		return nil, 0, httpx.Internal(err)
	}
	return list, total, nil
}

// Facets returns the brands and price range for the current search.
func (s *StoreService) Facets(ctx context.Context, f ProductQuery) (*dto.ProductFacets, error) {
	out := &dto.ProductFacets{Brands: []dto.BrandFacet{}}
	bq, err := s.applyFilters(ctx, s.publicProducts(ctx), f, true, false)
	if err != nil {
		return nil, err
	}
	if err := bq.Where("products.brand <> ''").Select("products.brand AS brand, COUNT(*) AS count").
		Group("products.brand").Scan(&out.Brands).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	sort.Slice(out.Brands, func(i, j int) bool {
		return strings.ToLower(out.Brands[i].Brand) < strings.ToLower(out.Brands[j].Brand)
	})
	pq, err := s.applyFilters(ctx, s.publicProducts(ctx), f, false, true)
	if err != nil {
		return nil, err
	}
	var bounds struct{ Min, Max int64 }
	if err := pq.Select("COALESCE(MIN(products.price_cents), 0) AS min, COALESCE(MAX(products.price_cents), 0) AS max").
		Scan(&bounds).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	out.MinPriceCents, out.MaxPriceCents = bounds.Min, bounds.Max
	return out, nil
}

// Featured lists the published products admins marked as featured.
func (s *StoreService) Featured(ctx context.Context, limit int) ([]models.Product, error) {
	var list []models.Product
	err := s.publicProducts(ctx).Where("products.featured = ?", true).Select("products.*").
		Preload("Seller").Preload("Category").
		Order("products.sponsored DESC, products.sold_count DESC, products.created_at DESC").
		Limit(limit).Find(&list).Error
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return list, nil
}

// PublicProduct returns a published product by slug or id.
func (s *StoreService) PublicProduct(ctx context.Context, slugOrID string) (*models.Product, error) {
	var p models.Product
	err := s.publicProducts(ctx).Where("products.slug = ? OR products.id = ?", slugOrID, slugOrID).
		Select("products.*").Preload("Seller").Preload("Category").First(&p).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("produto não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &p, nil
}

// Related returns other published products of the same category.
func (s *StoreService) Related(ctx context.Context, p *models.Product, limit int) ([]models.Product, error) {
	var list []models.Product
	err := s.publicProducts(ctx).Where("products.category_id = ? AND products.id <> ?", p.CategoryID, p.ID).
		Select("products.*").Preload("Seller").Preload("Category").
		Order("products.sponsored DESC, products.sold_count DESC").Limit(limit).Find(&list).Error
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return list, nil
}

// ParseCents reads a price in reais ("49.90" or "49,90") as cents.
func ParseCents(raw string) int64 {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ",", "."))
	if raw == "" {
		return 0
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || f <= 0 {
		return 0
	}
	return int64(f*100 + 0.5)
}
