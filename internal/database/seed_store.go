package database

import (
	"time"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// Store seed: the Wash Home seller and the category tree, plus (demo only) a
// sponsor (sponsor@washhome.com / 123456) and sample products. Idempotent like
// the rest of the seed: existing rows are left as they are.

const demoSponsorSellerID = "seller-demo-autobrilho"

var productNamespace = uuid.MustParse("6f0b5f1e-3a7d-4f5b-9a55-0d8b9a0c2c11")

type seedCategory struct {
	id, name string
	children [][2]string // id, name
}

var storeCategories = []seedCategory{
	{"cat-limpeza", "Produtos de limpeza", [][2]string{{"cat-shampoos", "Shampoos automotivos"}, {"cat-ceras", "Ceras e selantes"}, {"cat-interior", "Limpeza de interior"}, {"cat-desengraxantes", "Desengraxantes"}}},
	{"cat-equipamentos", "Ferramentas e equipamentos", [][2]string{{"cat-lavadoras", "Lavadoras de alta pressão"}, {"cat-aspiradores", "Aspiradores"}, {"cat-politrizes", "Politrizes"}}},
	{"cat-insumos", "Materiais e insumos", [][2]string{{"cat-microfibras", "Microfibras e panos"}, {"cat-aplicadores", "Esponjas e aplicadores"}, {"cat-baldes", "Baldes e borrifadores"}}},
	{"cat-epis", "EPIs", [][2]string{{"cat-luvas", "Luvas"}, {"cat-oculos", "Óculos e máscaras"}, {"cat-calcados", "Calçados e aventais"}}},
	{"cat-acessorios", "Acessórios", [][2]string{{"cat-organizacao", "Organização"}, {"cat-iluminacao", "Iluminação"}}},
	{"cat-pecas", "Peças e componentes", [][2]string{{"cat-bicos", "Bicos e mangueiras"}, {"cat-reposicao", "Reposição de lavadoras"}}},
	{"cat-detalhamento", "Detalhamento profissional", [][2]string{{"cat-polimento", "Polimento"}, {"cat-vitrificacao", "Vitrificação"}}},
}

type seedProduct struct {
	seller, category, sku, name, brand, summary string
	price, compareAt                            int64
	stock, sold                                 int
	status                                      models.ProductStatus
	featured, sponsored                         bool
	specs                                       [][2]string
}

var storeProducts = []seedProduct{
	{models.PlatformSellerID, "cat-shampoos", "WH-SH-001", "Shampoo automotivo neutro 5 L", "AquaPro", "Rende até 400 lavagens, não remove cera", 8990, 10990, 42, 130, models.ProductPublished, true, false, [][2]string{{"Volume", "5 L"}, {"Diluição", "1:400"}, {"pH", "Neutro"}}},
	{models.PlatformSellerID, "cat-shampoos", "WH-SH-002", "Shampoo com cera de carnaúba 1 L", "AquaPro", "Limpa e protege em uma etapa", 3490, 0, 80, 210, models.ProductPublished, false, false, [][2]string{{"Volume", "1 L"}, {"Diluição", "1:200"}}},
	{models.PlatformSellerID, "cat-ceras", "WH-CE-001", "Cera líquida de rápida aplicação 500 ml", "Lumina", "Brilho e proteção por até 2 meses", 4590, 0, 35, 95, models.ProductPublished, false, false, [][2]string{{"Volume", "500 ml"}, {"Durabilidade", "Até 60 dias"}}},
	{models.PlatformSellerID, "cat-interior", "WH-IN-001", "Limpador multiuso para interior 1 L", "Lumina", "Plásticos, tecidos e couro sem resíduos", 2990, 0, 64, 180, models.ProductPublished, false, false, [][2]string{{"Volume", "1 L"}, {"Superfícies", "Plástico, tecido e couro"}}},
	{models.PlatformSellerID, "cat-desengraxantes", "WH-DE-001", "Desengraxante concentrado APC 5 L", "Torque", "Para motor, caixas de roda e chassis", 6990, 0, 18, 60, models.ProductPublished, false, false, [][2]string{{"Volume", "5 L"}, {"Diluição", "1:10 a 1:50"}}},
	{models.PlatformSellerID, "cat-lavadoras", "WH-LA-001", "Lavadora de alta pressão 2.100 psi", "Torque", "Motor de indução, mangueira de 8 m", 129900, 149900, 6, 14, models.ProductPublished, true, false, [][2]string{{"Pressão", "2.100 psi"}, {"Vazão", "420 L/h"}, {"Tensão", "220 V"}, {"Garantia", "12 meses"}}},
	{models.PlatformSellerID, "cat-aspiradores", "WH-AS-001", "Aspirador de pó e água 20 L", "Torque", "1.400 W, com soprador e bocal para estofados", 49900, 0, 9, 22, models.ProductPublished, false, false, [][2]string{{"Potência", "1.400 W"}, {"Capacidade", "20 L"}, {"Tensão", "127 V ou 220 V"}}},
	{models.PlatformSellerID, "cat-politrizes", "WH-PO-001", "Politriz roto-orbital 6\"", "Torque", "Velocidade variável, ideal para iniciantes", 69900, 0, 0, 31, models.ProductPublished, false, false, [][2]string{{"Diâmetro", "6 polegadas"}, {"Órbita", "8 mm"}, {"Rotação", "2.000 a 6.000 rpm"}}},
	{models.PlatformSellerID, "cat-microfibras", "WH-MI-001", "Kit 10 microfibras 40x40 cm", "Microtex", "350 g/m², sem bordas, não risca", 5990, 7490, 120, 340, models.ProductPublished, true, false, [][2]string{{"Gramatura", "350 g/m²"}, {"Tamanho", "40 x 40 cm"}, {"Quantidade", "10 unidades"}}},
	{models.PlatformSellerID, "cat-aplicadores", "WH-AP-001", "Aplicadores de espuma (6 un.)", "Microtex", "Para cera, selante e hidratante", 1990, 0, 75, 88, models.ProductPublished, false, false, nil},
	{models.PlatformSellerID, "cat-baldes", "WH-BA-001", "Balde 20 L com grade separadora", "AquaPro", "Evita que a sujeira volte para a luva", 7490, 0, 22, 47, models.ProductPublished, false, false, [][2]string{{"Capacidade", "20 L"}}},
	{models.PlatformSellerID, "cat-luvas", "WH-EP-001", "Luvas nitrílicas (caixa com 100)", "SafeHand", "Resistentes a químicos, tamanho M", 4290, 0, 50, 150, models.ProductPublished, false, false, [][2]string{{"Material", "Nitrila"}, {"Quantidade", "100 unidades"}}},
	{models.PlatformSellerID, "cat-oculos", "WH-EP-002", "Óculos de proteção antiembaçante", "SafeHand", "CA aprovado, lente incolor", 2490, 0, 40, 33, models.ProductPublished, false, false, [][2]string{{"Certificação", "CA 10346"}}},
	{models.PlatformSellerID, "cat-calcados", "WH-EP-003", "Avental impermeável de PVC", "SafeHand", "Ajustável, para lavagem e detalhamento", 3990, 0, 28, 19, models.ProductPublished, false, false, nil},
	{models.PlatformSellerID, "cat-iluminacao", "WH-AC-001", "Lanterna de inspeção LED recarregável", "Lumina", "Revela marcas de polimento e hologramas", 11990, 0, 15, 12, models.ProductPublished, false, false, [][2]string{{"Autonomia", "4 h"}, {"Temperatura de cor", "5.700 K"}}},
	{models.PlatformSellerID, "cat-bicos", "WH-PE-001", "Bico canhão de espuma 1 L", "AquaPro", "Encaixe universal para lavadoras", 8990, 0, 30, 76, models.ProductPublished, false, false, [][2]string{{"Reservatório", "1 L"}, {"Encaixe", "Engate rápido 1/4\""}}},

	{demoSponsorSellerID, "cat-vitrificacao", "AB-VT-001", "Vitrificador cerâmico 9H 50 ml", "Detalhe Fino", "Proteção de até 3 anos com brilho espelhado", 18990, 22990, 25, 41, models.ProductPublished, true, true, [][2]string{{"Dureza", "9H"}, {"Durabilidade", "Até 3 anos"}, {"Rendimento", "1 carro médio"}}},
	{demoSponsorSellerID, "cat-polimento", "AB-PO-001", "Composto polidor de corte 1 kg", "Detalhe Fino", "Remove riscos leves e oxidação", 9490, 0, 40, 58, models.ProductPublished, false, true, [][2]string{{"Peso", "1 kg"}, {"Etapa", "Corte"}}},
	{demoSponsorSellerID, "cat-polimento", "AB-PO-002", "Boinas de espuma 6\" (kit corte, polimento e lustro)", "Detalhe Fino", "Três densidades, velcro reforçado", 7990, 0, 32, 27, models.ProductPublished, false, false, nil},
	{demoSponsorSellerID, "cat-interior", "AB-IN-001", "Hidratante de couro 500 ml", "Detalhe Fino", "Hidrata e protege sem deixar brilho", 6490, 0, 20, 0, models.ProductPendingReview, false, false, [][2]string{{"Volume", "500 ml"}}},
	{demoSponsorSellerID, "cat-ceras", "AB-CE-001", "Selante sintético 250 ml", "Detalhe Fino", "", 8990, 0, 0, 0, models.ProductDraft, false, false, nil},
}

func seedStore(db *gorm.DB) error {
	platform := models.Seller{ID: models.PlatformSellerID, Kind: models.SellerPlatform, Name: "Wash Home", Slug: "wash-home", Email: "loja@washhome.com", Status: models.SellerActive}
	if err := db.FirstOrCreate(&platform, "id = ?", platform.ID).Error; err != nil {
		return err
	}
	for i, c := range storeCategories {
		root := models.ProductCategory{ID: c.id, Name: c.name, Slug: c.id[4:], Position: i, Active: true}
		if err := db.FirstOrCreate(&root, "id = ?", root.ID).Error; err != nil {
			return err
		}
		for j, ch := range c.children {
			parent := c.id
			sub := models.ProductCategory{ID: ch[0], ParentID: &parent, Name: ch[1], Slug: ch[0][4:], Position: j, Active: true}
			if err := db.FirstOrCreate(&sub, "id = ?", sub.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func seedDemoStore(db *gorm.DB, password string) error {
	sponsor := models.Seller{ID: demoSponsorSellerID, Kind: models.SellerSponsor, Name: "AutoBrilho Distribuidora", Slug: "autobrilho", Email: "contato@autobrilho.com.br", Phone: "(11) 3333-4444", Document: "12.345.678/0001-90", Status: models.SellerActive, CommissionPercent: 12, Plan: "parceiro"}
	if err := db.FirstOrCreate(&sponsor, "id = ?", sponsor.ID).Error; err != nil {
		return err
	}
	sponsorUser, err := findOrCreateDemoUser(db, models.RoleSponsor, "Carla Mendes", "sponsor@washhome.com", "(11) 95555-4444", password)
	if err != nil {
		return err
	}
	member := models.SellerMember{UserID: sponsorUser.ID, SellerID: demoSponsorSellerID}
	if err := db.FirstOrCreate(&member, "user_id = ?", sponsorUser.ID).Error; err != nil {
		return err
	}

	now := time.Now().UTC()
	for i, sp := range storeProducts {
		id := uuid.NewSHA1(productNamespace, []byte(sp.seller+"/"+sp.sku)).String()
		var exists int64
		if err := db.Unscoped().Model(&models.Product{}).Where("id = ?", id).Count(&exists).Error; err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		specs := []models.ProductSpec{}
		for _, s := range sp.specs {
			specs = append(specs, models.ProductSpec{Label: s[0], Value: s[1]})
		}
		created := now.Add(-time.Duration(len(storeProducts)-i) * 26 * time.Hour)
		p := models.Product{
			ID: id, SellerID: sp.seller, CategoryID: sp.category, SKU: sp.sku, Name: sp.name,
			Slug: slugFor(sp.name, id), Summary: sp.summary, Brand: sp.brand,
			Description: sp.summary + ".\n\nProduto de uso profissional, testado por Washers da plataforma.",
			PriceCents:  sp.price, CompareAtPriceCents: sp.compareAt, Stock: sp.stock, SoldCount: sp.sold,
			Status: sp.status, Featured: sp.featured, Sponsored: sp.sponsored, Specs: specs, Images: []string{},
			CreatedAt: created,
		}
		if sp.status == models.ProductPublished {
			p.ApprovedAt, p.PublishedAt = &created, &created
		}
		if err := db.Create(&p).Error; err != nil {
			return err
		}
	}
	return nil
}

// slugFor builds a stable slug for seeded products.
func slugFor(name, id string) string {
	out := []rune{}
	dash := false
	for _, r := range []rune(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out = append(out, r)
			dash = false
		case r >= 'A' && r <= 'Z':
			out = append(out, r+32)
			dash = false
		default:
			if folded, ok := accentFold[r]; ok {
				out = append(out, folded)
				dash = false
			} else if !dash && len(out) > 0 {
				out = append(out, '-')
				dash = true
			}
		}
	}
	for len(out) > 0 && out[len(out)-1] == '-' {
		out = out[:len(out)-1]
	}
	return string(out) + "-" + id[:6]
}

var accentFold = map[rune]rune{
	'á': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'é': 'e', 'ê': 'e', 'í': 'i', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ú': 'u', 'ç': 'c',
	'Á': 'a', 'É': 'e', 'Í': 'i', 'Ó': 'o', 'Ú': 'u', 'Ç': 'c', 'Ê': 'e', 'Ô': 'o', 'Ã': 'a', 'Õ': 'o',
}
