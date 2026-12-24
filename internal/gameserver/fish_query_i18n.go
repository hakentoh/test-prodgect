package gameserver

import (
	"fmt"
	"math"
	"strings"

	"rf4server/internal/i18n"
)

type fishQueryCopy struct {
	contactName     string
	help            string
	timeout         string
	gearCap         string
	unavailable     string
	noPlan          string
	familyLure      string
	familyFloat     string
	familyBottom    string
	familyOther     string
	familyWrap      string
	drift           string
	jig             string
	steady          string
	equivalentBaits string
	unknownWater    string
	playerOffset    string
	planLine        string
	worldPoint      string
	seaSpot         string
	sonarZone       string
	reference       string
	uniform         string
	missingFamily   string
	rateNote        string
	region          string
	regionApprox    string
	methodFloat     string
	methodBottom    string
	methodLure      string
	methodJigging   string
	methodSoft      string
	methodMeat      string
	methodSeaBottom string
	speciesMissing  string
	catalogMissing  string
	mapMissing      string
	saveFailed      string
	helpCommands    []string
	queryPrefixes   []string
}

var fishQueryZH = fishQueryCopy{
	contactName:     "查鱼助手",
	help:            fishQueryHelp,
	timeout:         fishQueryTimeoutReply,
	gearCap:         "装备限重已开启，请先拿起要使用的鱼竿再查询。",
	unavailable:     "暂时无法查询，请确认地图和鱼种后重试。",
	noPlan:          "当前地图、当前条件没有可行方案，可指定其他地图。",
	familyLure:      "路亚",
	familyFloat:     "手杆",
	familyBottom:    "底钓",
	familyOther:     "其他",
	familyWrap:      "【%s】",
	drift:           "·顺水漂流",
	jig:             "·阶梯",
	steady:          "·表水收线",
	equivalentBaits: "%s（同效饵 %d 个）",
	unknownWater:    "本图水域数据不足，暂不推荐区域，仅供选饵和钓法参考。",
	playerOffset:    "距你约 %.0f 米（地图差 X %s / Z %s，直线）",
	planLine:        "%d. %s · %s · 理论 %.2f条/小时",
	worldPoint:      "   世界落点 X %.1f / Z %.1f",
	seaSpot:         "（%d米钓点）",
	sonarZone:       "（声呐区%d）",
	reference:       "攻略参考点：%s（未参与概率计算）",
	uniform:         "鱼群分布未开启，不推荐区域。",
	missingFamily:   "仅列出当前条件下有可行方案的钓法。",
	rateNote:        "理论速率不计搏鱼、收鱼时间。",
	region:          "区域%s %s:%s～%s:%s（上限不含）",
	regionApprox:    "约",
	methodFloat:     "浮钓",
	methodBottom:    "底钓",
	methodLure:      "路亚",
	methodJigging:   "海钓铁板",
	methodSoft:      "海钓软饵",
	methodMeat:      "海钓鱼肉",
	methodSeaBottom: "海钓底钓",
	speciesMissing:  "未找到鱼种，请输入鱼名、拼音前缀或鱼种编号",
	catalogMissing:  "鱼种或地图资料暂不可用",
	mapMissing:      "地图未识别，请用地图全名或level编号",
	saveFailed:      "查询回复保存失败",
	helpCommands:    []string{"帮助", "菜单", "help"},
	queryPrefixes:   []string{"查鱼", "查询"},
}

var fishQueryPT = fishQueryCopy{
	contactName: "Assistente de peixes",
	help: "Envie: nome do peixe [mapa]\nExemplo: Pardelha Comum; Pardelha Comum level_015_tunguska.\nO nome aceita o nome em português, o nome chinês, o prefixo em pinyin ou o código da espécie.\nO mapa padrão é o atual. A resposta agrupa artificial, boia e fundo, com até três planos por grupo (área, isca e método). Só entram mapas com coordenadas conferidas. A taxa é teórica por hora e não inclui a espera do cliente.\nA consulta costuma ser rápida; em mapas complexos, reserve cerca de 3 segundos. O resultado volta por mensagem pessoal.\n\n" +
		"Cálculo: uma vara, uma isca e sem ceva. Primeiro filtra a área, depois escolhe a isca; não garante o melhor ponto do mapa. A área não calcula ponto a ponto profundidade, fundo e correnteza.\n" +
		"Água e terra: com dados do mapa, a consulta olha o centro e os quatro cantos; qualquer ponto com água mantém a célula. Células mistas podem ter terra. Sem dados do mapa, a terra não é excluída.\n" +
		"A taxa teórica não inclui espera do cliente, vara ocupada, briga, recolhimento, novo arremesso nem a proteção ao cair na água. Não é a captura real nem uma previsão da próxima hora.",
	timeout:         "A consulta esgotou o tempo (limite de 3 segundos). Tente de novo.",
	gearCap:         "O limite de peso do equipamento está ligado. Pegue a vara que vai usar e consulte de novo.",
	unavailable:     "Não foi possível consultar agora. Confira o mapa e a espécie e tente de novo.",
	noPlan:          "Neste mapa e nestas condições não há plano viável. Você pode indicar outro mapa.",
	familyLure:      "Artificial",
	familyFloat:     "Vara de mão",
	familyBottom:    "Fundo",
	familyOther:     "Outros",
	familyWrap:      "[%s]",
	drift:           " · deriva a favor da corrente",
	jig:             " · jig em degraus",
	steady:          " · recolhimento na superfície",
	equivalentBaits: "%s (%d iscas equivalentes)",
	unknownWater:    "Os dados de água deste mapa são insuficientes; a área não é recomendada. Use só a isca e o método como referência.",
	playerOffset:    "A cerca de %.0f m de você (diferença no mapa X %s / Z %s, linha reta)",
	planLine:        "%d. %s · %s · teórico %.2f peixes/hora",
	worldPoint:      "   Ponto no mundo X %.1f / Z %.1f",
	seaSpot:         " (ponto de %d m)",
	sonarZone:       " (zona de sonar %d)",
	reference:       "Ponto de referência do guia: %s (não entra no cálculo)",
	uniform:         "A distribuição dos cardumes está desligada; a área não é recomendada.",
	missingFamily:   "Só entram os métodos com plano viável nestas condições.",
	rateNote:        "A taxa teórica não conta o tempo de briga nem de recolhimento.",
	region:          "Área%s %s:%s～%s:%s (o limite superior fica de fora)",
	regionApprox:    " aprox.",
	methodFloat:     "Boia",
	methodBottom:    "Fundo",
	methodLure:      "Artificial",
	methodJigging:   "Jigging marítimo",
	methodSoft:      "Isca soft marítima",
	methodMeat:      "Isca de peixe marítima",
	methodSeaBottom: "Fundo marítimo",
	speciesMissing:  "Espécie não encontrada. Digite o nome do peixe, o prefixo em pinyin ou o código.",
	catalogMissing:  "Os dados de espécie ou mapa estão indisponíveis no momento.",
	mapMissing:      "Mapa não reconhecido. Use o nome completo do mapa ou o código level.",
	saveFailed:      "Não foi possível salvar a resposta da consulta",
	helpCommands:    []string{"ajuda", "menu", "help", "帮助", "菜单"},
	queryPrefixes:   []string{"consultar", "查鱼", "查询"},
}

func fishQueryCopyFor(language string) fishQueryCopy {
	if language == "pt" {
		return fishQueryPT
	}
	return fishQueryZH
}

func (c fishQueryCopy) familyLabel(f fishQueryFamily) string {
	switch f {
	case fishQueryFamilyLure:
		return c.familyLure
	case fishQueryFamilyFloat:
		return c.familyFloat
	case fishQueryFamilyBottom:
		return c.familyBottom
	default:
		return c.familyOther
	}
}

func (c fishQueryCopy) isHelp(text string) bool {
	if strings.TrimSpace(text) == "" {
		return true
	}
	for _, command := range c.helpCommands {
		if strings.EqualFold(text, command) {
			return true
		}
	}
	return false
}

func (s *Server) fishQueryContactName() string {
	if s == nil {
		return fishQueryZH.contactName
	}
	return fishQueryCopyFor(s.chatLanguage()).contactName
}

func (s *Server) localizeFishQueryPlan(language string, plan FishQueryPlan) FishQueryPlan {
	if language == "" || language == "zh" {
		return plan
	}
	plan.BaitName = i18n.ItemName(language, plan.Bait, plan.BaitName)
	return plan
}

func (s *Server) localizeFishQueryError(language string, err error) string {
	if err == nil {
		return ""
	}
	copy := fishQueryCopyFor(language)
	switch err.Error() {
	case fishQueryZH.speciesMissing:
		return copy.speciesMissing
	case fishQueryZH.catalogMissing:
		return copy.catalogMissing
	case fishQueryZH.mapMissing:
		return copy.mapMissing
	case errFishQueryRegionMapUnsupported.Error():
		if language == "pt" {
			return "A consulta por área ainda não cobre este mapa."
		}
		return err.Error()
	case errFishQueryWaterInvalid.Error():
		if language == "pt" {
			return "Os dados de água e terra são inválidos. Gere de novo e reinicie o serviço do jogo."
		}
		return err.Error()
	default:
		return err.Error()
	}
}

func formatFishQueryReplyLang(language, fishName string, result *FishQueryResponse) string {
	return formatFishQueryReplyWithPlayerLang(language, fishName, result, fishQueryPlayerRef{}, "")
}

func formatFishQueryReplyWithPlayerLang(language, fishName string, result *FishQueryResponse, ref fishQueryPlayerRef, playerLevel string) string {
	copy := fishQueryCopyFor(language)
	fishName = fishQueryName(fishName)
	if len(result.Plans) == 0 {
		return fishName + "\n" + copy.noPlan
	}
	lines := []string{result.Plans[0].MapName + " · " + fishName}
	reference := ""
	uniform := false
	unknownWater := false
	missingFamily := false
	for _, family := range fishQueryFamilyRenderOrder {
		plans := make([]FishQueryPlan, 0, fishQueryPlansPerFamily)
		for _, plan := range result.Plans {
			if fishQueryFamilyForRig(plan.RigType) == family {
				plans = append(plans, plan)
			}
		}
		if len(plans) == 0 {
			if family != fishQueryFamilyOther {
				missingFamily = true
			}
			continue
		}
		if len(plans) > fishQueryPlansPerFamily {
			plans = plans[:fishQueryPlansPerFamily]
		}
		lines = append(lines, fmt.Sprintf(copy.familyWrap, copy.familyLabel(family)))
		for i, plan := range plans {
			method := fishQueryMethodLabelLang(language, plan)
			if plan.Action == "drift" {
				method += copy.drift
			} else if plan.Action == "jig" {
				method += copy.jig
			} else if plan.Action == "steady" && plan.LureLayer == lureSurfaceLayer {
				method += copy.steady
			}
			bait := plan.BaitName
			if plan.EquivalentBaits > 1 {
				bait = fmt.Sprintf(copy.equivalentBaits, bait, plan.EquivalentBaits)
			}
			lines = append(lines, fmt.Sprintf(copy.planLine, i+1, bait, method, plan.TheoreticalPerHour))
			if plan.Region != nil && !result.WaterFiltered {
				unknownWater = true
			} else if plan.Region != nil {
				lines = append(lines, "   "+formatFishQueryRegionLang(language, *plan.Region))
				if ref.ok && playerLevel != "" && plan.Map == playerLevel {
					if offset, ok := formatFishQueryPlayerOffsetLang(language, *plan.Region, ref); ok {
						lines = append(lines, "   "+offset)
					}
				}
			} else if plan.X != nil && plan.Z != nil {
				point := fmt.Sprintf(copy.worldPoint, *plan.X, *plan.Z)
				if sonarChartLevel(plan.Map) {
					if spot := seaGuideSpotForPoint(*plan.X, *plan.Z); spot > 0 {
						point += fmt.Sprintf(copy.seaSpot, spot)
					}
				}
				if plan.Zone > 0 {
					point += fmt.Sprintf(copy.sonarZone, plan.Zone)
				}
				lines = append(lines, point)
			} else if reference == "" && len(plan.References) > 0 {
				reference = plan.References[0].Coordinate
			}
			uniform = uniform || plan.CoordinateKind == "region_uniform"
		}
	}
	if reference != "" {
		lines = append(lines, fmt.Sprintf(copy.reference, reference))
	}
	if unknownWater {
		lines = append(lines, copy.unknownWater)
	}
	if uniform {
		lines = append(lines, copy.uniform)
	}
	if missingFamily {
		lines = append(lines, copy.missingFamily)
	}
	lines = append(lines, copy.rateNote)
	return strings.Join(lines, "\n")
}

func formatFishQueryPlayerOffsetLang(language string, region FishQueryRegion, ref fishQueryPlayerRef) (string, bool) {
	text, ok := formatFishQueryPlayerOffset(region, ref)
	if !ok || language == "" || language == "zh" {
		return text, ok
	}
	copy := fishQueryCopyFor(language)
	if !ref.ok {
		return "", false
	}
	px, pz := ref.x/fishQueryWorldUnitsPerMapUnit, ref.z/fishQueryWorldUnitsPerMapUnit
	nx := math.Min(math.Max(px, region.MinX), region.MaxX)
	nz := math.Min(math.Max(pz, region.MinZ), region.MaxZ)
	dx, dz := nx-px, nz-pz
	meters := fishQueryWorldUnitsPerMapUnit * math.Hypot(dx, dz)
	return fmt.Sprintf(copy.playerOffset, meters, formatFishQueryDelta(dx), formatFishQueryDelta(dz)), true
}

func formatFishQueryRegionLang(language string, r FishQueryRegion) string {
	copy := fishQueryCopyFor(language)
	var labels [4]string
	approx := ""
	for i, value := range [4]float64{r.MinX, r.MinZ, r.MaxX, r.MaxZ} {
		rounded := math.Round(value*100) / 100
		if math.Abs(rounded-value) > 1e-9 {
			approx = copy.regionApprox
		}
		labels[i] = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", rounded), "0"), ".")
	}
	return fmt.Sprintf(copy.region, approx, labels[0], labels[1], labels[2], labels[3])
}

func fishQueryMethodLabelLang(language string, plan FishQueryPlan) string {
	copy := fishQueryCopyFor(language)
	switch plan.RigType {
	case 1:
		return copy.methodFloat
	case 12:
		return copy.methodBottom
	case 5:
		return copy.methodLure
	case 50:
		return copy.methodJigging
	case 51:
		return copy.methodSoft
	case 52:
		return copy.methodMeat
	case 55:
		return copy.methodSeaBottom
	}
	return plan.RigName
}
