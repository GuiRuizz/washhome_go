package handlers

import (
	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/models"
)

// Tutorial is one how-to card. The web and the app show the list of the
// user's role right after login, and Washers keep them in a Tutoriais tab.
type Tutorial struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Steps []string `json:"steps"`
	// Feature, when set, is the feature flag the tutorial depends on: clients hide it when off.
	Feature string `json:"feature,omitempty"`
}

var tutorials = map[models.Role][]Tutorial{
	models.RoleCustomer: {
		{ID: "vehicles", Title: "Cadastre seu veículo", Steps: []string{
			"Em Perfil > Meus veículos, adicione carro ou moto com placa, cor e tipo.",
			"O tipo define o preço: moto é o mais barato, van o mais caro.",
			"Marque um veículo como principal para ele já vir escolhido nos pedidos.",
		}},
		{ID: "booking", Title: "Peça uma lavagem", Steps: []string{
			"Toque em Solicitar lavagem e escolha os veículos do pedido.",
			"Escolha o serviço e os adicionais de cada veículo. Para moto aparecem só os serviços que servem para ela.",
			"Informe o endereço e escolha Lavar agora ou um horário agendado.",
			"Revise o resumo, aplique um cupom se tiver e pague.",
		}},
		{ID: "tracking", Title: "Acompanhe o Washer", Steps: []string{
			"Em Pedidos você vê o status: aceito, a caminho, chegou e lavando.",
			"Quando o Washer está a caminho, o mapa mostra onde ele está.",
			"Antes da lavagem começar, você pode enviar fotos do veículo como ele está.",
		}},
		{ID: "finish", Title: "Finalize com o código", Steps: []string{
			"Durante a lavagem aparece no pedido um código de 6 caracteres.",
			"Confira o serviço e passe o código ao Washer só quando estiver tudo certo.",
			"Depois avalie o Washer: a nota ajuda outros clientes.",
		}},
		{ID: "detail", Title: "Detail com orçamento", Feature: models.FeatureDetail, Steps: []string{
			"No pedido, escolha Detail com orçamento: uma loja parceira busca o veículo e devolve.",
			"Escolha a loja livre no horário e marque o que quer que seja feito.",
			"A loja manda o orçamento em até 10 minutos e você tem 30 minutos para aprovar.",
		}},
	},
	models.RoleProvider: {
		{ID: "availability", Title: "Fique disponível", Steps: []string{
			"Na tela Serviços, ligue a chave Disponível para receber pedidos.",
			"Desligue quando parar de trabalhar: assim nenhum pedido fica esperando por você.",
			"Mantenha o app aberto para o cliente ver sua posição no mapa.",
		}},
		{ID: "accept", Title: "Aceite um serviço", Steps: []string{
			"Os pedidos perto de você aparecem em Serviços disponíveis, com veículo, endereço e valor.",
			"Pedidos para agora têm 5 minutos para alguém aceitar. Depois disso eles expiram.",
			"Toque em Aceitar: o botão já mostra quanto você ganha. O serviço passa para Em andamento.",
		}},
		{ID: "steps", Title: "Do caminho até a lavagem", Steps: []string{
			"Abra o serviço e toque em Estou a caminho. O cliente passa a ver você no mapa.",
			"Use o botão de rota para abrir a navegação até o endereço.",
			"Ao chegar, toque em Cheguei. Quando começar, toque em Iniciar lavagem.",
			"Confira o veículo, os adicionais pedidos e se o endereço tem água e energia.",
		}},
		{ID: "photos", Title: "Fotos de depois", Steps: []string{
			"Durante a lavagem e depois dela, envie fotos do veículo pronto.",
			"As fotos são sua prova em caso de reclamação. Mostre todos os lados.",
			"O app grava o horário de cada foto automaticamente.",
		}},
		{ID: "finish", Title: "Conclua com o código do cliente", Steps: []string{
			"No fim, peça ao cliente o código de 6 caracteres que aparece no app dele.",
			"Digite o código em Concluir serviço. Sem o código, o pagamento não é liberado.",
			"Se o cliente não passar o código, envie fotos e peça a análise do suporte.",
		}},
		{ID: "wallet", Title: "Carteira e saques", Steps: []string{
			"O valor de cada serviço concluído cai em Carteira.",
			"Cadastre sua chave Pix. Toda quarta o disponível vai para ela, sem taxa.",
			"Você pode sacar antes: alguns saques por semana são grátis e os outros têm taxa.",
		}},
		{ID: "goals", Title: "Metas e bônus", Steps: []string{
			"Em Carteira > Metas você vê as metas do período e quanto falta para cada nível.",
			"Cada nível alcançado vira bônus na sua carteira.",
		}},
		{ID: "detail", Title: "Loja de detail", Feature: models.FeatureDetail, Steps: []string{
			"Tem uma loja com CNPJ de estética automotiva? Cadastre em Detail.",
			"Depois da aprovação do admin, defina os dias, o horário, os motoristas e as opções de serviço.",
			"Quando chegar um pedido, envie o orçamento em até 10 minutos.",
			"Busque o veículo, faça o serviço na loja e devolva. Atualize o status em cada etapa.",
		}},
		{ID: "store", Title: "Loja de produtos", Feature: models.FeatureStore, Steps: []string{
			"Em Loja você compra produtos e materiais para as lavagens.",
			"Cadastre um endereço de entrega e acompanhe o pedido por lá.",
		}},
	},
}

// Tutorials returns the how-to cards of the caller's role (empty for admins and sponsors).
func (h *Handler) Tutorials(c *gin.Context) {
	list := tutorials[middleware.CurrentRole(c)]
	if list == nil {
		list = []Tutorial{}
	}
	httpx.OK(c, list)
}
