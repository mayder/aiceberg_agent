# DECISOES.md

Registro de decisões arquiteturais, técnicas e operacionais relevantes.

## DEC-20261104-03 — confirmar configuração própria no polling existente

Mudança de versão persistida pelo ingest do HUB assíncrono solicita um GET
completo no ConfigSync existente para que config-report não seja pulado por204.
Não fazer rede no callback de recepção nem criar outro worker/timer. Relay e
repetições não disparam sync extra; falha de ACK mantém a confirmação pendente.
Reutilizar auth, assinatura, cadência e controles atuais; não repetir comandos
por replay manual. Rollback:0.8.61, preservando estado e aceitando a lacuna de
confirmação. Candidato0.8.62 depende de autorização para push/publicação/piloto.

Este arquivo existe para evitar que decisões importantes fiquem espalhadas em backlog, escopo, comentários ou histórico de chat.

## Quando registrar

- Escolha de stack, biblioteca, provider ou framework.
- Criação de abstração.
- Mudança de boundary.
- Exceção a padrão.
- Decisão de não refatorar agora.
- Trade-off de prazo, risco, performance ou compatibilidade.
- Mudança de estratégia de teste, deploy ou rollback.
- Decisão que a IA provavelmente rediscutiria no futuro se não estivesse documentada.

## Regras

- Decisão registrada deve ser curta e objetiva.
- Não registrar decisão trivial.
- Se uma decisão substituir outra, marcar a anterior como `substituída`.
- Se uma decisão for revertida, registrar motivo e forma de reversão.
- Decisões aceitas devem ser consideradas fonte de verdade até serem substituídas ou revertidas.

## Modelo

```txt
### DEC-YYYYMMDD-01 - Título

Status: proposta | aceita | substituída | revertida
Data:
Contexto:
Decisão:
Alternativas consideradas:
Consequências:
Impacto em testes:
Impacto em rollback:
Como reverter:
Referências:
```

## Decisões

### DEC-20261128-08 - Separar a leitura privilegiada do inventário PHP

- Status: aceita para implementação e laboratório. Ativação é decisão do piloto.
- Contexto: o Agente 70 do Inspect recebeu os pacotes via dpkg. Sua conta não
  conseguiu ler os processos PHP, e o FPM do host usa namespace de montagem
  privado.
- Decisão: oferecer unidade systemd opcional com binário dedicado, sem
  rede externa, prazo curto e saída normalizada em arquivo root:grupo.
  O Agente continua sem os privilégios do coletor e mantém a autorização
  existente por superfície. Em namespace de montagem diferente, exigir
  a mesma raiz e o mesmo inode do executável visto pelo host.
- Consequência: a ausência, a adulteração ou o vencimento da observação
  não podem produzir cobertura completa pelo novo caminho.
- Rollback: desligar o timer e remover a seleção do arquivo no ambiente
  do Agente. A configuração direta e o checkpoint anterior permanecem válidos.
- Referências: `RUNBOOK.md` e ensaio Linux em `TESTES.md`.

### DEC-20261106-01 - Reconciliar PKG-134 e separar entrega operacional

- Status: aceita para planejamento; reconciliação na main autorizada pelo usuário.
- Decisão: preservar backoff/transporte/config-report/store e contenção central
  existentes; manter L01 diagnóstico/contrato, L02 espera/aplicação segura,
  L03 relatos/estado, L04 complemento Web/consumidores efetivos e L05 testes/docs.
- Evidência: erro de aplicação em ConfigSync retorna após apply_failed sem chamar
  recordFailure; backoff de transporte não comprova controle dessa falha. Contenção
  de notificação no Web não equivale a correção do host ou redução de relatos.
- Fronteiras: agente controla tentativa/diagnóstico; servidor conserva política,
  isolamento, história e deduplicação. Reusar consumidores; Runtime só muda se a
  compatibilidade/ownership efetivos exigirem, sem migração antecipada de API-006.
- Gates separados: publicação de consumidores/agente assinado, homologação de
  compatibilidade/recuperação e piloto real com baseline/medição/aceite humano.
  Nenhum ganho produtivo ou causa física do host289 é presumido.
- Impacto: documentação somente; não autoriza implementação, SQL, chamada remota,
  reparo de host, rollout ou push. Preservar decisão anterior do mesmo pacote.
- Rollback: reverter a reconciliação documental preservando código/config/outbox,
  contenção central e histórico. Pacote continua com implementação pendente.
- Referências: demandas.md PKG-134; aiceberg_web/DEMANDAS.md PKG-134.

### DEC-20261030-01 - Diagnóstico de configuração na borda com proteção central

- Status: aceita para o planejamento do PKG-134; implementação pendente.
- Contexto: falhas locais de configuração repetidas ampliaram o incidente289.
- Decisão: Agent identifica causa local, controla tentativas e agrega relatos;
  Web conserva política de notificação, segurança e deduplicação. Complementa
  DEC-20260929-02: regra global/escalada não migra para o agente.
- Contrato: evolução aditiva do config-report, com qualificação de HUB/Relay,
  API-006 e fallback PHP. Runtime só recebe adaptação no consumidor existente
  se o contrato efetivo exigir; não antecipar migração nem criar outro motor.
- Alternativas: enviar toda tentativa ao servidor ou transferir toda decisão ao
  agente; rejeitadas por custo e divergência de políticas, respectivamente.
- Testes: ciclo de falha/mudança/recuperação, restart, estado não gravável,
  limites de recursos, Windows/Linux e compatibilidade entre versões.
- Rollback: agente anterior assinado com defesa central preservada, sem apagar
  dados/outbox/arquivos conflitantes. Reversão de boundary exige decisão nova.
- Referências: DEMANDAS.md PKG-134; aiceberg_web/DEMANDAS.md PKG-134.

### DEC-20260929-02 - Agent coleta na borda e o Runtime decide no servidor

- Status: aceita
- Contexto: superar a cobertura do Zabbix exige novos protocolos, discovery, failover e extensões, enquanto o backend está migrando do Yii2 para o Runtime Go. Colocar regra global, SLA ou escalada no agente criaria múltiplas fontes de verdade.
- Decisao: o agente executa coleta/probes locais e de borda, discovery local, transporte e runners isolados. O `aiceberg_runtime` é autoritativo para templates, macros, preprocessing global, regras, histórico, escalada, SLI/SLO, assignment e ownership. Configuração sensível chega assinada e versionada; segredo permanece por referência quando possível. Extensão nunca executa dentro do processo principal sem sandbox.
- Alternativas consideradas: implementar as 29 capacidades no Web/PHP, decidir alertas no HUB ou permitir plugin in-process. Foram rejeitadas por duplicação, divergência e risco de estabilidade/segurança.
- Consequencias: PKG-115/116/117/120/121 do Agent dependem dos contratos Runtime correspondentes; o agente preserva adapters legados durante a janela e reporta estado `unsupported`/`stale` em vez de OK.
- Impacto em testes: contract tests Agent↔Runtime, budgets, falha isolada, redaction, upgrade/rollback e matriz por protocolo/SO são obrigatórios.
- Impacto em rollback: desativar capability/configuração assinada ou voltar a versão anterior do agente; o Runtime preserva ownership e histórico.
- Como reverter: registrar decisão substituta coordenada com Runtime/Web e migrar ownership com sombra, canário e drenagem.
- Referências: `DEMANDAS.md` PKG-115, PKG-116, PKG-117, PKG-120 e PKG-121; `aiceberg_web/docs/architecture/programa-superioridade-zabbix.md`.

### DEC-20260703-01 - Destino do self-update Linux segue o binario em execucao

- Status: aceita
- Contexto: hosts Linux podem executar o agente fora de `/usr/local/bin`, como `/opt/aiceberg/bin/aiceberg_agent`; o launcher antigo podia aplicar o pacote no destino default e reiniciar o serviço ainda apontando para outro binário.
- Decisao: o agente exporta `AICEBERG_UPDATE_BIN_DST` igual ao executável em uso. O launcher/apply Linux resolvem destino por prioridade: `AICEBERG_UPDATE_BIN_DST`, `AICEBERG_AGENT_BIN`, `/usr/local/bin/aiceberg_agent`.
- Alternativas consideradas: exigir ajuste manual de `AUTO_UPDATE_COMMAND` por cliente ou manter apenas fallback no script.
- Consequencias: instalações em caminho alternativo atualizam o binário correto; instalações legadas em `/usr/local/bin` continuam compatíveis.
- Impacto em testes: `TestSelfUpdate_RunCommand` valida `AICEBERG_UPDATE_BIN_DST == AICEBERG_AGENT_BIN`; `bash -n` cobre sintaxe dos scripts Linux.
- Impacto em rollback: publicar versão anterior do agente ou definir `AICEBERG_UPDATE_BIN_DST` explicitamente no comando manual.
- Como reverter: remover a exportação de `AICEBERG_UPDATE_BIN_DST` e voltar o default rígido do launcher/apply.

### DEC-20260624-01 - Perfil local de performance como seção aditiva do sysmetrics

- Status: aceita
- Contexto: o web precisa correlacionar lentidão da aplicação com evidência local do host sem criar endpoint novo nem quebrar agentes legados.
- Decisao: emitir `performance_profile` dentro do payload `sysmetrics` enviado a `/v1/ingest/metrics`, derivado de CPU, memória, disco, rede, processos, sanity e agente. O contrato é opcional e inclui lacunas quando uma fonte estiver desativada ou indisponível.
- Alternativas consideradas: criar endpoint dedicado ou coletor paralelo para performance.
- Consequencias: menor risco de rollout e compatibilidade preservada; o perfil usa métricas acumuladas quando não houver amostragem por janela.
- Impacto em testes: `go test ./internal/platform/collectors/sysmetrics` cobre contrato e redaction.
- Impacto em rollback: remover `performance_profile` da allowlist de métricas ou publicar versão anterior do agente.
- Como reverter: reverter alterações em `sysmetrics` e `metricsKeys`.

### DEC-20260618-01 - Matriz evidencial para evolucao Datadog-like do agente

- Status: aceita
- Contexto: a evolucao do agente para capacidades Datadog-like envolve mudancas coordenadas no `aiceberg_agent` e no `aiceberg_web`, com risco de quebrar snapshots, ingestao, canal, update remoto e Agentless HUB.
- Decisao: usar a matriz unica do web em `docs/agente_datadog_paridade.md` e manter neste repo o inventario tecnico `docs/pkg58_inventario_agente_atual.md`. Cada pacote de runtime deve preservar contratos atuais, introduzir flags/configs de rollback e preencher evidencia por ambiente antes de declarar paridade.
- Alternativas consideradas: manter backlog local solto ou implementar capacidades por demanda sem matriz.
- Consequencias: PKG-59 a PKG-72 precisam apontar dependencias, validacao e rollback antes de fechar.
- Impacto em testes: PKG-58 exige validacao documental e checks dos dois repos; runtime novo exige testes por pacote.
- Impacto em rollback: nenhum runtime novo e ativado por esta decisao.
- Como reverter: corrigir ou remover os documentos do PKG-58 antes de iniciar pacote dependente.

### DEC-20260618-02 - Runtime v2 compativel por metadados aditivos

- Status: aceita
- Contexto: PKG-59 precisa criar base para Collector, Forwarder, Scheduler, Supervisor e ExtensionRuntime sem quebrar os coletores legados nem os snapshots do web.
- Decisao: criar `internal/domain/runtime` com contratos internos e marcar o pipeline atual como `2-compatible`. `CollectAndBuffer` adiciona metadados opcionais ao corpo JSON (`schema_version`, `agent_pipeline_version`, `collector_name`, `ingest_endpoint`) preservando as secoes antigas. O health local e o snapshot remoto expõem a versao do pipeline e o scheduler snapshot.
- Alternativas consideradas: refatorar todo `app.Run` de uma vez ou criar um runtime paralelo. Ambas aumentariam risco de regressao.
- Consequencias: novos coletores podem migrar para o contrato v2 sem alterar endpoints atuais.
- Impacto em testes: testes unitarios cobrem metadados, health e snapshot de runtime.
- Impacto em rollback: publicar a versao anterior do agente; o backend ignora campos aditivos.
- Como reverter: remover injecao de metadados e voltar `CollectAndBuffer` ao corpo original.

### DEC-20260618-03 - Logs v2 usam campos aditivos no contrato legado

- Status: aceita
- Contexto: PKG-60 precisa evoluir logs com parsing, redaction, cursor e filtros sem quebrar `/v1/logs/raw`, SOC/NOC e agentes ja instalados.
- Decisao: manter o coletor `oslogs` e adicionar campos opcionais por evento, com `schema_version=1`, `redaction_status`, atributos JSON sanitizados, origem real e contagem agregada `dropped_count`. Filtros locais aceitos por env/config remota nao persistem conteudo descartado.
- Alternativas consideradas: criar endpoint novo de logs ou persistencia nova no agente.
- Consequencias: o backend continua aceitando eventos antigos e novos; recursos avancados como OTLP, dual-shipping e listeners locais ficam em pacotes proprios.
- Impacto em testes: unitarios cobrem redaction, JSON attributes, multiline e filtros; build Windows do coletor e validado por `GOOS=windows`.
- Impacto em rollback: desativar `OSLOG_ENABLED`/flags remotas de logs ou publicar versao anterior.
- Como reverter: remover campos aditivos e filtros do coletor `oslogs`.

### DEC-20260619-01 - Cursor de arquivo considera identidade e fronteira de linha

- Status: aceita
- Contexto: PKG-60 ja resetava cursor quando o arquivo ficava menor, mas podia reutilizar offset antigo se um log fosse truncado/recriado com tamanho maior que o offset anterior ou rotacionado por troca de inode.
- Decisao: persistir chave auxiliar de identidade do arquivo no cursor POSIX e validar que o offset salvo continua em fronteira de linha antes de reutiliza-lo.
- Consequencias: reduz perda parcial de linhas e duplicacao indevida em restart, truncamento e rotacao comum sem alterar o contrato `/v1/logs/raw`.
- Impacto em testes: `TestCollectorPersistsCursorAcrossRestartAndHandlesRotation` cobre restart sem duplicacao, truncamento e rotacao.
- Impacto em rollback: publicar binario anterior ou remover a chave auxiliar; cursores antigos continuam compativeis porque a chave adicional e opcional.
- Como reverter: remover `fileIdentityCursorKey`, `fileIdentity` e `cursorAtLineBoundary` do coletor POSIX.

### DEC-20260618-04 - Metricas custom usam receptor local desligado por padrao

- Status: aceita
- Contexto: PKG-61 precisa permitir metricas de aplicacoes locais sem compartilhar credencial da API e sem misturar com snapshots base do host.
- Decisao: criar coletor `custommetrics`, desligado por padrao, com UDP DogStatsD-like, UDS POSIX e HTTP local loopback. O coletor agrega por janela e envia contrato aditivo em `body.custom_metrics` para `/v1/ingest/metrics`.
- Alternativas consideradas: exigir integracao direta da app com a API ou criar persistencia nova no agente.
- Consequencias: o backend preserva o payload em `raw_json`; materializacao/telas podem evoluir sem quebrar o agente.
- Impacto em testes: unitarios cobrem parser, agregacao, limite de cardinalidade, HTTP local, UDP, UDS e evidencia opt-in do PKG-61.
- Impacto em rollback: desligar `CUSTOM_METRICS_ENABLED` ou config remota `custom_metrics.enabled=false`.
- Como reverter: remover o coletor do scheduler e ignorar `body.custom_metrics`.

### DEC-20260618-05 - OTLP inicial usa HTTP/JSON local

- Status: aceita
- Contexto: PKG-62 precisa receber OpenTelemetry sem criar dependencias pesadas ou quebrar o agente atual.
- Decisao: suportar primeiro OTLP HTTP/JSON em loopback, desligado por padrao. Metrics e traces seguem para `/v1/ingest/metrics`; logs seguem para `/v1/logs/raw`. OTLP gRPC/protobuf fica para evolucao posterior.
- Alternativas consideradas: embutir collector OpenTelemetry completo ou exigir sidecar externo.
- Consequencias: apps com exporter HTTP/JSON podem enviar sinais basicos; persistencia APM dedicada fica para PKG-63. O fechamento operacional valida app de exemplo, servico simples instrumentado e redaction; gRPC/protobuf permanece fora deste pacote.
- Impacto em testes: unitarios cobrem ingestao HTTP/JSON de metrics, logs e traces.
- Impacto em rollback: desligar `OTLP_ENABLED` ou config remota `otlp.enabled=false`.
- Como reverter: remover coletores `otlp_*` do scheduler.

### DEC-20260618-06 - Containers iniciam por Docker socket opt-in e autodiscovery seguro

- Status: aceita
- Contexto: PKG-64 precisa descobrir workloads sem exigir agente Kubernetes nem dependencias externas.
- Decisao: criar coletor `containers`, desligado por padrao, usando Docker API via socket Unix local para discovery, metricas basicas, logs JSON com cursor/redaction e autodiscovery por labels. Containerd entra por `ctr` local para metadados e checks; metricas/logs nativos de containerd ficam para hardening futuro.
- Alternativas consideradas: depender do Docker CLI ou embutir SDK externo.
- Consequencias: hosts Docker podem enviar inventario, metricas, logs e checks descobertos sem quebrar host metrics; env vars e volumes nao sao coletados.
- Impacto em testes: unitarios cobrem normalizacao, labels sensiveis, stats, lifecycle, autodiscovery e ausencia de env/volume sensivel no payload.
- Impacto em rollback: desligar `CONTAINER_ENABLED` ou config remota `containers.enabled=false`.
- Como reverter: remover coletor `containers` do scheduler.

### DEC-20260618-07 - Kubernetes usa API do cluster, RBAC minimo e Metrics API opcional

- Status: aceita
- Contexto: PKG-65 precisa instalar o agente como DaemonSet e coletar metadados Kubernetes sem exigir cluster agent nem permissao ampla por padrao.
- Decisao: criar manifest direto e Helm chart com ServiceAccount, ClusterRole somente leitura para `nodes`, `pods`, `pods/log` e `events`, alem de coletor opt-in via API Kubernetes usando o token da ServiceAccount. Metrics API `metrics.k8s.io` e consultada de forma opcional; ausencia de Metrics Server nao falha o coletor.
- Alternativas consideradas: usar SDK Kubernetes, coletar direto do kubelet ou introduzir Cluster Agent agora.
- Consequencias: entrega discovery de node/pod/container, events, logs de pod, annotations, checks descobertos e metricas quando disponiveis, com baixa dependencia externa; kubelet direto e Cluster Agent ficam fora do gate inicial.
- Impacto em testes: unitarios cobrem normalizacao, sanitizacao, logs, autodiscovery e Metrics API; cluster real fica para homologacao PKG-69.
- Impacto em rollback: remover DaemonSet/Helm ou desligar `KUBERNETES_ENABLED`.
- Como reverter: remover coletor `kubernetes` do scheduler e apagar os manifests.

### DEC-20260618-08 - Checks locais usam allowlist sem shell generico

- Status: aceita
- Contexto: PKG-66 precisa executar checks locais extensiveis sem transformar config remota em execucao arbitraria.
- Decisao: criar coletor `localchecks`, desligado por padrao, com contrato aditivo em `body.local_checks`, timeout por check, manifests locais instalaveis e allowlist de tipos (`http`, `tcp`, `openmetrics` e checks basicos de integracoes). Nao ha shell generico, comando livre, PowerShell remoto ou script arbitrario.
- Alternativas consideradas: plugins executaveis externos ja no primeiro pacote ou reusar Agentless remoto para tudo.
- Consequencias: checks locais simples rodam no agente sem duplicar Agentless remoto; upgrade de manifest nao altera config do check e rollback operacional desliga o coletor.
- Impacto em testes: unitarios cobrem HTTP, TCP, OpenMetrics, bloqueio de tipo nao permitido, redaction, falha, rollback e upgrade de manifest.
- Impacto em rollback: desligar `LOCAL_CHECKS_ENABLED` ou config remota `local_checks.enabled=false`.
- Como reverter: remover coletor `localchecks` do scheduler.

### DEC-20260618-09 - Fleet usa snapshot sanitizado e flare sem shell

- Status: aceita
- Contexto: PKG-67 precisa apoiar operacao de frota, rollout e diagnostico sem coletar segredo nem abrir execucao remota generica.
- Decisao: expor `fleet_runtime` no snapshot sanitizado com versao, modo, config hash, drift basico e estado de rollback; adicionar comando permitido `collect_support_flare` com redaction recursiva.
- Alternativas consideradas: coletar arquivos arbitrarios por comando remoto ou criar um agente de frota separado.
- Consequencias: o backend pode montar visao de frota e canario usando evidencias existentes; coleta profunda de bundle fica restrita a allowlist e pode evoluir incrementalmente.
- Impacto em testes: unitarios cobrem redaction do flare e allowlist do comando.
- Impacto em rollback: remover comando da allowlist ou desabilitar no backend.
- Como reverter: remover `collect_support_flare` e `fleet_runtime` do snapshot.

### DEC-20260618-10 - Config sensivel exige assinatura HMAC opt-in

- Status: aceita
- Contexto: PKG-68 precisa endurecer update, config remota e credenciais sem quebrar agentes legados.
- Decisao: validar HMAC-SHA256 em payload sensivel quando `REMOTE_CONFIG_SIGNATURE_SECRET` estiver configurado, com modo obrigatorio por `REMOTE_CONFIG_SIGNATURE_REQUIRED`. Downgrade de update sem `force` e bloqueado, token rotation persiste novo token sem logar segredo, e `security_runtime` expõe estado sem valores sensiveis.
- Alternativas consideradas: exigir assinatura obrigatoria imediatamente ou esperar backend completo de PKI.
- Consequencias: rollout pode ativar assinatura por cliente/frota; cadeia Ed25519 e revogacao backend foram evoluidas no mesmo pacote; FIPS fica para homologacao real.
- Impacto em testes: unitarios cobrem assinatura, payload sensivel sem assinatura, downgrade e rotacao.
- Impacto em rollback: desativar `REMOTE_CONFIG_SIGNATURE_REQUIRED` ou permitir unsigned sensitive temporariamente.
- Como reverter: remover validação de assinatura e token rotation do config payload.

### DEC-20260618-16 - Update valida cadeia Ed25519 de artefato

- Status: aceita
- Contexto: SHA256 valida integridade do download, mas nao prova a origem do artefato publicado.
- Decisao: adicionar validacao opt-in/obrigatoria de assinatura Ed25519 do update sobre versao, SHA256 e `signing_key_id`, ativada por `AUTO_UPDATE_TRUST_PUBLIC_KEY` ou `AUTO_UPDATE_TRUST_REQUIRED=true`.
- Alternativas consideradas: manter apenas SHA256 ou exigir PKI completa imediatamente.
- Consequencias: agentes legados continuam aceitando SHA256; clientes regulados podem exigir assinatura antes do `apply`; publicacao oficial precisa gerar assinatura correspondente.
- Impacto em testes: unitarios cobrem assinatura valida e assinatura invalida antes do `apply`.
- Impacto em rollback: remover `AUTO_UPDATE_TRUST_REQUIRED` ou limpar `AUTO_UPDATE_TRUST_PUBLIC_KEY` durante janela controlada.
- Como reverter: publicar agente anterior ou remover os campos de assinatura do payload remoto.

### DEC-20260618-11 - Homologacao operacional separa local de ambiente real

- Status: aceita
- Contexto: PKG-69 precisa provar maturidade por ambiente e falha, sem tratar `./check.sh` local como homologacao multiplataforma.
- Decisao: criar `scripts/pkg69_operational_homologation.sh` e `docs/pkg69_operational_matrix.md` para registrar evidencia local, prontidao de ferramentas e pendencias por Windows, Linux, Docker, Kubernetes, proxy, disco, payload e update rollback.
- Alternativas consideradas: declarar pacotes anteriores como fechados apenas por testes unitarios e check local.
- Consequencias: a matriz diferencia validacao local de validacao real; pendencias reais seguem explicitas ate execucao em ambiente controlado.
- Impacto em testes: script roda testes focados e `./check.sh`.
- Impacto em rollback: nao altera runtime.
- Como reverter: remover script/matriz sem impacto no binario.

### DEC-20260619-01 - Intervalo de sysmetrics configuravel para reduzir overhead

- Status: aceita
- Contexto: validacao real do agente `70` em Ubuntu user-mode mostrou CPU ~7.7% com sysmetrics a cada 10s, acima do limite inicial de fechamento do PKG-69.
- Decisao: adicionar `METRICS_INTERVAL` para controlar o intervalo da coleta principal de metricas do host, mantendo default `10` segundos para compatibilidade retroativa.
- Alternativas consideradas: desligar coletores via prefs, aumentar todos os intervalos de forma global ou aceitar CPU acima do limite.
- Consequencias: ambientes reais podem reduzir overhead sem recompilar nem desativar capacidades; fechamento do gate ainda exige evidencia real por host.
- Impacto em testes: unitarios cobrem env customizado e fallback para default quando o valor nao e positivo.
- Impacto em rollback: remover `METRICS_INTERVAL` do ambiente volta ao default anterior de 10s.
- Como reverter: restaurar binario anterior ou remover o campo/configuracao e voltar ao ticker hardcoded.

### DEC-20260619-02 - Fechamento de logs exige evidencia real separada de teste controlado

- Status: aceita
- Contexto: PKG-60 tem testes controlados cobrindo parsing, cursor, Graylog/GELF, Linux auth, app JSON, texto comum, Windows Security e Sysmon, mas esses testes nao provam comportamento em fonte real operacional.
- Decisao: criar gate `scripts/pkg60_logs_evidence_gap_report.sh` para distinguir evidencia controlada de homologacao real. O pacote so pode ser aceito quando os cenarios `pkg60-real-os-files`, `pkg60-real-source-formats` e `pkg60-real-journald-windows-channels` tiverem bundles reais e `PKG60_ACCEPT_CLOSURE=true`.
- Alternativas consideradas: fechar PKG-60 com evidencias controladas ou reaproveitar genericamente a matriz PKG-69.
- Consequencias: o pacote permaneceu bloqueado de forma objetiva ate haver prova real de Windows EventLog, Linux syslog/auth, Graylog, app JSON/texto, journald, Security/System/Application e Sysmon; em 2026-06-19 o gate passou com 3/3 evidencias reais e aceite explicito.
- Impacto em testes: `./check.sh` passa a rodar o self-test do gate; `PKG60_GAP_REPORT_REQUIRE_COMPLETE=true` falha enquanto faltar qualquer bundle real.
- Impacto em rollback: nao altera runtime; remover o gate volta ao controle manual por checklist.
- Como reverter: remover scripts do gate, self-test no `check.sh` e referencias em docs.

### DEC-20260619-03 - APM inicial fecha por traces, correlacao e overhead de OTLP, sem profiler

- Status: aceita
- Contexto: PKG-63 precisa validar alto volume, erro de aplicacao, jornada log -> trace -> servico -> host e overhead antes de habilitar APM para cliente, mas profiler continuo foi explicitamente colocado fora do escopo inicial.
- Decisao: aceitar o APM inicial quando o receiver OTLP HTTP/JSON provar sampling com erro/span lento preservados, log correlato e host/service preservados, usando `docs/evidence/pkg63/apm-high-volume-error-20260619T183604Z`; overhead de ativacao ampla fica coberto pela evidencia PKG-69 `high-volume-overhead`.
- Alternativas consideradas: bloquear todo o APM ate implementar profiler ou declarar profiler coberto por traces.
- Consequencias: APM/traces inicial pode ser fechado sem falsa paridade de profiler; a matriz continua marcando profiler como fora do escopo inicial ate pacote/decisao futura.
- Impacto em testes: `TestPKG63APMHighVolumeErrorJourneyEvidence` cobre 80 spans, `dropped_count`, erro, span lento e jornada correlata.
- Impacto em rollback: desligar OTLP/APM com `OTLP_ENABLED=false` ou ajustar `APM_TRACE_SAMPLE_RATE=1` para remover descarte por sampling.
- Como reverter: remover a evidencia/teste dedicado e voltar o PKG-63 para pendente de validacao.

### DEC-20260618-12 - USM e workload security evoluem sobre networkcapture

- Status: aceita
- Contexto: PKG-70 precisa descobrir servicos sem instrumentacao, dependencias e sinais de workload security sem criar grafo paralelo nem exigir eBPF em todos os hosts.
- Decisao: evoluir `networkcapture` com payloads aditivos `service_map`, `network_performance` e `workload_security`, ativados por `network_advanced_enabled`, `usm_enabled` e `workload_security_enabled`. O modo `network_passive_mode=ebpf` apenas declara tentativa de system probe e degrada para socket/netlink quando nao suportado.
- Alternativas consideradas: criar novo coletor USM separado ou exigir eBPF como dependencia obrigatoria.
- Consequencias: backend antigo continua aceitando payloads atuais; USM fica opt-in, auditavel e com fallback claro. Workload security gera evidencia SOC, sem acao destrutiva automatica.
- Impacto em testes: unitarios cobrem servico inferido, dependencia por trafego, fallback eBPF, NPM e sinais de seguranca.
- Impacto em rollback: desligar `network_advanced_enabled`, `usm_enabled`, `workload_security_enabled`, `network_pcap_enabled` e voltar `network_passive_mode=socket`.
- Como reverter: ignorar/remover os blocos aditivos e manter `networkcapture` legado.

### DEC-20260619-18 - PKG-70 fecha com eBPF opt-in e evidencia controlada

- Status: aceita
- Contexto: a validacao real do PKG-69 ja cobre permissao eBPF restrita, Docker, Kubernetes e overhead, mas a versao atual do PKG-70 nao entrega um system probe eBPF produtivo obrigatorio.
- Decisao: fechar o PKG-70 com contrato aditivo, fallback seguro e evidencia controlada `docs/evidence/pkg70/network-usm-workload-20260619T192000Z`, sem declarar eBPF kernel ativo como superioridade ou requisito de ativacao ampla.
- Alternativas consideradas: bloquear o pacote ate um probe eBPF produtivo ou declarar a presenca de `/sys/fs/bpf` como prova suficiente.
- Consequencias: o agente entrega USM/workload security inicial, NPM e service map com privacidade; hosts sem permissao continuam em socket/netlink/pcap; eBPF produtivo fica para hardening futuro.
- Impacto em testes: teste dedicado gera bundle com fluxo `web -> api -> postgres`, contrato `ebpf_probe`, fallback, porta exposta, sinais SOC e redaction.
- Impacto em rollback: desligar `network_advanced_enabled`, `usm_enabled`, `workload_security_enabled`, `network_pcap_enabled` e voltar `network_passive_mode=socket`.
- Como reverter: remover o teste/evidencia e voltar os checkboxes de validacao do PKG-70 para pendente.

### DEC-20260618-13 - Integracoes avancadas exigem manifest e estado de homologacao

- Status: aceita
- Contexto: PKG-71 precisa ampliar checks locais sem virar catalogo sem qualidade nem duplicar Agentless.
- Decisao: evoluir `localchecks` com manifests versionados, status `official|beta|experimental`, OpenMetrics com allowlist/cardinalidade e JMX apenas via Jolokia HTTP. Integracoes profundas de WMI e bancos ficam beta/experimental ate validacao real.
- Alternativas consideradas: embutir plugins executaveis externos ou coletar JMX/WMI por comando local.
- Consequencias: o agente continua sem shell arbitrario; integracoes oficiais tem manifest, teste e rollback; ativacao ampla de beta/experimental fica bloqueada por governanca operacional.
- Impacto em testes: unitarios cobrem OpenMetrics, cardinalidade, Jolokia e metadados oficiais.
- Impacto em rollback: desativar a integracao especifica em `local_checks` ou `local_checks_enabled=false`.
- Como reverter: remover manifests novos e voltar ao runtime de checks basicos do PKG-66.

### DEC-20260619-19 - PKG-71 fecha com homologacao minima por evidencia controlada

- Status: aceita
- Contexto: as integracoes avancadas precisam de evidencia objetiva sem liberar beta/experimental em producao por acidente.
- Decisao: fechar o PKG-71 com `docs/evidence/pkg71/advanced-integrations-20260619T200500Z`, cobrindo `/metrics`, Jolokia, WMI/IIS guard, reachability de banco/fila/web server, falha controlada e bloqueio beta sem homologacao.
- Alternativas consideradas: exigir bancos reais e Windows Server real para fechar o pacote ou tratar unitarios antigos como suficientes.
- Consequencias: o catalogo fica pronto para canario/homologacao por cliente; Windows Server real, bancos produtivos e marketplace amplo continuam exigindo `homologation_ref` e rollback por integracao antes de ativacao ampla.
- Impacto em testes: teste dedicado gera bundle com status por integracao e checa ausencia de vazamento de `credentials_ref` e metricas negadas.
- Impacto em rollback: remover a integracao especifica de `local_checks` ou desligar `local_checks_enabled=false`.
- Como reverter: remover a evidencia/teste dedicado e voltar checkboxes de validacao do PKG-71 para pendente.

### DEC-20260618-14 - Diferenciais AIceberg começam por evidencia contextual deterministica

- Status: aceita
- Contexto: PKG-72 precisa mostrar diferenciais de NOC/SOC, IA local, offline e agent+agentless sem declarar superioridade sem benchmark.
- Decisao: adicionar `contextual_evidence` ao snapshot seguro com evidencias, lacunas, regras deterministicas, privacidade, offline-first e estrategia agent+agentless. `superiority_benchmark.claim_allowed=false` permanece ate haver comparacao objetiva.
- Alternativas consideradas: embutir LLM local no agente ou declarar superioridade por implementacao de pacotes.
- Consequencias: o backend pode exibir evidencias e lacunas sem mudar ingestao; IA local fica limitada a regras auditaveis e sem acao destrutiva.
- Impacto em testes: unitario cobre snapshot, privacidade sensivel, bloqueio de acao destrutiva e bloqueio de claim.
- Impacto em rollback: ignorar `contextual_evidence` no backend ou remover o bloco do snapshot.
- Como reverter: remover `buildContextualEvidenceSnapshot` sem afetar coletores existentes.

### DEC-20260619-20 - PKG-72 fecha com diferenciais funcionais e superioridade bloqueada

- Status: aceita
- Contexto: PKG-72 exige evidencias de NOC/SOC contextual, IA local, offline-first, privacidade, Agent+Agentless e benchmark sem permitir claim fraco contra Datadog.
- Decisao: fechar o pacote com `docs/evidence/pkg72/contextual-ai-offline-20260619T193000Z`, que anexa cinco evidencias auditaveis ao gate final e mantem `superiority_benchmark.claim_allowed=false`. A evidencia de benchmark valida a trava de governanca, nao uma declaracao comercial de superioridade.
- Alternativas consideradas: declarar superioridade por implementacao dos diferenciais ou bloquear o pacote ate um lab Datadog produtivo. A primeira violaria a governanca; a segunda impediria fechar os diferenciais funcionais ja validados.
- Consequencias: o agente entrega diferenciais operacionais prontos para homologacao por cliente; qualquer claim de superioridade segue dependente de benchmark Datadog comparavel, raw evidence e revisao operacional.
- Impacto em testes: gate final roda `go test ./internal/bootstrap ./internal/data/local/outbox`, valida as cinco evidencias anexadas e exige `PKG72_ACCEPT_CLOSURE=true`.
- Impacto em rollback: ignorar `contextual_evidence` no backend ou desligar o diferencial por configuracao sem alterar ingestao, scheduler, outbox ou Agentless.
- Como reverter: remover o bundle de evidencia e voltar o PKG-72 para pendente de validacao.

### DEC-20260619-21 - PKG-73 adiciona contrato SOC aditivo aos logs do agente

- Status: aceita
- Contexto: PKG-54 no web precisa de origem real, elegibilidade e tipo SOC por log sem depender apenas do Graylog nem inferir tudo por texto.
- Decisao: criar normalizador comum `internal/common/soclog` e enriquecer eventos de `oslogs`, journald, Windows EventLog, OTLP logs, Docker logs e Kubernetes pod logs com campos `aiceberg_*`, motivo de roteamento e campos SOC seguros. O agente sugere origem/elegibilidade; a decisao final LOG/NOC/SOC permanece no web.
- Alternativas consideradas: deixar todo roteamento no backend ou exigir Graylog como unica fonte de enriquecimento. Ambas foram rejeitadas por fragilidade e dependencia operacional.
- Consequencias: payloads antigos seguem validos; payloads novos carregam evidencia auditavel para PKG-54; DistributedCOM 10028 e logs operacionais nao viram SOC critico por padrao.
- Impacto em testes: unitarios cobrem Windows Security, Sysmon, DCOM operacional, Linux auth, Graylog/GELF, app JSON, journald, Docker, Kubernetes e OTLP; compilacao cruzada valida build Windows.
- Impacto em rollback: desligar logs, remover overrides `aiceberg.*` ou publicar versao anterior do agente.
- Como reverter: ignorar campos `aiceberg_*` no backend e remover o enriquecimento dos coletores.

### DEC-20260620-22 - PKG-74 descobre candidatos locais sem coletar tudo automaticamente

- Status: aceita
- Contexto: para POCs e investigação real, o agente precisa encontrar automaticamente IIS, Nginx, Apache, aplicações, bancos, filas, EventLog Security, Linux auth, Docker, Kubernetes, OTLP/APM e dependências locais. Coletar tudo que for encontrado por padrão criaria ruído, risco de segredo e custo de IA.
- Decisao: criar discovery local read-only, bounded e sanitizado que emite candidatos `log_source_discovery_v1`. O agente calcula evidência, confiança, severidade mínima, volume estimado, risco, utilidade, lacunas e permissões; a coleta ampla só ativa com configuração aprovada, assinada e escopada pelo web.
- Alternativas consideradas: exigir configuração manual por cliente ou coletar todos os arquivos/canais descobertos automaticamente. A primeira mantém lacuna operacional; a segunda viola governança de custo, segurança e privacidade.
- Consequencias: o agente passa a alimentar inventário e contexto de IA/NOC/SOC sem depender de Graylog, mas preserva controle humano/operacional para ativação de fonte, severidade `error+`, limites de volume, redaction e rollback.
- Impacto em testes: fixtures e evidências devem cobrir Linux, Windows, container, Kubernetes, OTLP/APM, permissão negada, segredo, severidade, volume, API indisponível, perda de rede, disco cheio/outbox e rollback.
- Impacto em rollback: desligar discovery por flag, ignorar `log_source_discovery_v1`, remover fontes aprovadas e manter coletas atuais.
- Como reverter: remover o coletor de discovery e publicar versão anterior sem afetar `oslogs`, snapshots, outbox ou auto-update.

### DEC-20260620-23 - Discovery roda no endpoint de métricas com contrato aditivo

- Status: aceita
- Contexto: a web já persiste snapshots de métricas e envia configuração remota assinada no retorno do ingest. Criar endpoint novo aumentaria acoplamento e risco de compatibilidade.
- Decisao: publicar `log_source_discovery_v1` como coletor periódico no endpoint `/v1/ingest/metrics`, com `collect_now=log_source_discovery` aceito pelo canal e pelo controle. O payload é aditivo e pode ser ignorado por web antiga.
- Consequencias: agentes antigos continuam compatíveis, a web nova governa aprovação por fingerprint e o agente só coleta fontes aprovadas por `logs.win_channels`/`logs.files`.
- Rollback: desligar `LOG_DISCOVERY_ENABLED`, remover o comando de coleta imediata ou publicar versão anterior do agente.

### DEC-20260620-24 - Timeout transitório do próprio agente não deve virar erro coletável

- Status: aceita
- Contexto: logs locais do próprio `aiceberg_agent` com `config sync failed`, `ping challenge failed` e `transport failed` por `context deadline exceeded` foram coletados de `/var/log/messages` e analisados pela IA como problema do cliente.
- Decisao: falhas transitórias classificadas pelo backoff em `ConfigSync`, `PingBackend` e `FlushOutbox` passam a ser registradas como `INFO`/backoff. `ERROR` fica reservado para falha permanente, erro local de persistência, update, coleta ou condição que exige intervenção.
- Consequencias: o agente continua observável por snapshot/canal/contadores, mas evita alimentar o coletor de logs com auto-ruído de conectividade. A correção runtime exige versão `0.8.14`.
- Impacto em testes: testes focados garantem que falhas transitórias não escrevem no logger de erro.
- Rollback: publicar versão anterior do agente; a web continua protegida pelo filtro de ingestão.

### DEC-20260620-25 - Endpoints de controle do agente também assinam identidade

- Status: aceita
- Contexto: com `agent_identity_strict_enabled=1`, os agentes `0.8.14` autenticavam com token válido e confirmavam update, mas `selfheal-commands`/`selfheal-report`/`error-report` ainda não enviavam `X-Agent-Identity`, gerando falso alerta de identidade obrigatória.
- Decisao: centralizar o header de autenticação dos clientes de controle em `AgentControlClient`, incluindo `Authorization` e `X-Agent-Identity` quando a identidade local estiver provisionada.
- Consequencias: clientes com identidade estrita mantêm segurança sem ruído de token/identidade durante self-heal e relato de erro do worker.
- Rollback: publicar versão anterior do agente e desligar temporariamente `agent_identity_strict_enabled` no cliente afetado se houver regressão operacional.

### DEC-20260620-26 - ACK explícito de configuração aplicada

- Status: aceita
- Contexto: o backend publicava novas versões de configuração e marcava envio como `sent`, mas o agente `0.8.15` aplicava localmente sem confirmar `/v1/agent/config-report`, deixando a web em `Pendente de ACK` após edições do operador.
- Decisao: o sync de configuração passa a enviar `config-report` com `status=applied`, versão, hash e mensagem após payload recebido, inclusive quando a versão já estava aplicada localmente. Em falha de persistência local, envia `apply_failed`. O HUB também encaminha `/v1/agent/config-report` para relays preservando autenticação e identidade.
- Consequencias: a web deixa de depender de inferência visual para confirmar configuração e consegue diferenciar recebido, aplicado e falha real.
- Rollback: publicar versão anterior do agente; a web continuará exibindo pendência até novo report ou evidência runtime.

### DEC-20260621-01 - Readiness EDR/NDR no runtime do agente

- Status: aceita
- Contexto: o agente roda em ambientes que podem ter EDR/NDR/SOC e seu comportamento legítimo de telemetria, discovery bounded, inventário, logs, auto-update e self-healing pode ser confundido com discovery, persistência ou beaconing.
- Decisao: adicionar modo `edr_safe`, aplicar caps conservadores e emitir `edr_ndr_readiness` no snapshot runtime com manifesto, política, allowlist mínima, módulos preservados, ações bloqueadas, lacunas e status de validação.
- Alternativas consideradas: não emitir manifesto e depender de documentação externa; ou recomendar allowlist ampla por diretório/processo. Ambas foram rejeitadas por baixa auditabilidade e risco de segurança.
- Impacto: o web consegue mostrar readiness por agente e o operador pode registrar validação, sem o agente tentar burlar ferramenta de segurança ou declarar compatibilidade com fornecedor sem evidência real.
- Rollback: desligar `EDR_SAFE`, voltar ao perfil padrão ou publicar versão anterior do agente.

### DEC-20260623-01 - Política EDR/NDR remota prevalece sobre fallback local

- Status: aceita
- Contexto: a web precisa resolver lacunas de readiness sem exigir edição manual no host, mas o agente só aplicava modo seguro EDR/NDR por env ou campos legados dentro de `collect`.
- Decisao: aceitar o bloco `edr_ndr` da configuração remota, persistir a política em prefs e usar essa política efetiva no snapshot `edr_ndr_readiness`. Variáveis `EDR_SAFE` seguem como fallback local.
- Impacto: a web consegue ativar modo seguro e remover lacunas de assinatura de config/update por configuração publicada; segredo de identidade ainda exige provisionamento local seguro, sem enviar segredo bruto pela config.
- Rollback: remover `edr_ndr` do payload ou desligar as flags na web; agentes antigos ignoram o bloco desconhecido.

### DEC-20260623-02 - Amostra controlada de observabilidade prova pipeline

- Status: aceita
- Contexto: custom metrics e APM/traces dependem de aplicações locais emitindo DogStatsD/HTTP ou OpenTelemetry. Em cliente sem app instrumentada, os blocos ficam vazios mesmo com o agente funcionando.
- Decisao: aceitar `validation_samples_enabled` em `custom_metrics` e `otlp`, persistir a preferência remota e emitir uma métrica e um span mínimos com origem `agent_controlled_sample`.
- Impacto: o operador consegue provar agente -> API -> persistência -> painel sem executar shell remoto e sem coletar dados de aplicação do cliente.
- Rollback: desligar a flag na web/config; o agente deixa de emitir amostras no próximo ciclo.

### DEC-20260715-01 - Identidade de ingest é credencial efêmera, não estado fixo do processo

- Status: aceita
- Contexto: agentes long-running calculavam `X-Agent-Identity` uma vez no start e persistiam essa claim nos envelopes da outbox. Como o backend valida `issued_at`, coletas e replay podiam ser rejeitados por `identity_claim_expired_or_invalid_issued_at` até restart/update.
- Decisao: coletores passam a usar provider cacheado de identidade, o flush renova credenciais de envelopes locais antes do envio, e `update-report` envia `X-Agent-Identity` atual por request. Envelopes encaminhados por HUB, marcados com `meta.via=hub`, preservam `Authorization` e `X-Agent-Identity` originais.
- Alternativas consideradas: aumentar a janela de validade no backend ou reiniciar agentes periodicamente. A primeira enfraquece o controle de identidade; a segunda cria dependência operacional e não corrige envelopes já retidos.
- Impacto: agentes podem rodar indefinidamente sem expirar a identidade de ingest, e a outbox local consegue se recuperar sem restart manual.
- Rollback: publicar versão anterior do agente; em emergência operacional, reiniciar o agente recria a identidade, mas não substitui a correção runtime.

### DEC-20260728-01 - Agente extrai sinais WordPress, backend decide a correlação

- Status: aceita
- Contexto: a política local `error+` eliminava access logs sem nível antes que o backend pudesse correlacioná-los.
- Decisão: o agente reconhece um conjunto limitado de ações WordPress de segurança, envia campos sanitizados e não declara comprometimento. O backend mantém a janela, a relação por IP, CVE, severidade e criação do caso.
- Segurança: valores de query nunca são enviados; apenas nomes de chaves limitados. Requisições comuns continuam fora da coleta para limitar volume e privacidade.
- Impacto: preserva o modelo reutilizável entre tenants sem acoplar o agente ao incidente do InspectApp.
- Rollback: voltar ao binário 0.8.42 e retirar o path da configuração.

### DEC-20260807-01 - Envelope excessivo de logs é substituído atomicamente na outbox

- Status: aceita
- Contexto: um lote de até 100 eventos de `oslogs` pode formar um envelope de 28 a 43 MB. O limite de 8 MiB entre envelopes impede o envio, mas não consegue drenar esse envelope já persistido.
- Decisao: antes do transporte, dividir somente envelopes de `/v1/logs/raw` pelo array `body.events`; gerar IDs determinísticos para as partes e substituir o original em uma única transação da outbox. Metadados do corpo e credenciais de roteamento são preservados.
- Alternativas consideradas: reduzir apenas o lote de coleta, o que não recupera filas existentes; ou gravar partes e confirmar o original em operações separadas, o que cria janela de perda ou duplicidade em caso de crash.
- Impacto: filas antigas podem ser recuperadas sem apagar dados; qualquer falha de serialização, evento individual excessivo ou falta de espaço mantém o envelope original intacto e diagnosticável.
- Rollback: publicar a versão anterior. Partes já criadas usam o contrato legado de `/v1/logs/raw` e continuam drenáveis; não apagar a outbox.

### DEC-20260808-01 - Releases do agente usam uma raiz Ed25519 própria e sem serviço pago

- Status: aceita
- Contexto: a política remota já exigia assinatura, mas a frota não tinha chave pública provisionada e o processo de build não gerava assinaturas. Isso causava `validation_failed/trust_chain` e incentivava exceções operacionais temporárias.
- Decisao: manter uma chave privada Ed25519 oficial fora do Git, integrar assinatura obrigatória ao build de release, publicar manifesto verificável e provisionar somente a chave pública nos instaladores. Desde `0.8.48`, a chave pública e a exigência de assinatura são também defaults compilados para cobrir instalações legadas sem arquivo de ambiente. O backend aceita para update remoto apenas artefato com manifesto, SHA256 e assinatura válidos.
- Alternativas consideradas: manter somente SHA256, desabilitar a política de assinatura ou contratar certificado/HSM. SHA256 isolado não prova autoria, desabilitar a política reduz segurança e serviço pago não é necessário para esta raiz interna.
- Impacto: a publicação passa a falhar fechada sem chave privada; agentes e backend conseguem rejeitar pacote adulterado ou assinado por chave desconhecida. A chave pública pode ser versionada; a privada não pode sair do bundle protegido.
- Rollback: preservar a chave anterior e os pacotes assinados durante a janela de rollback; restaurar binário/configuração anterior sem apagar a raiz pública em uso.

## Adaptacao deste projeto

- Projeto: `aiceberg_agent`
- Tipo: Agente Go
- Stack detectada: Go agent/CLI, gopsutil, NTP, SNMP
- Regra: adaptar comandos, camadas, testes, fixtures e limites conforme a realidade deste modulo Go.

## Modelo de decisao

### DEC-YYYYMMDD-01 - Titulo da decisao

- Contexto:
- Decisao:
- Alternativas consideradas:
- Impacto:
- Rollback:


## DEC-20260916-01 — Paralelismo limitado e controle de fila no Agentless

- Até oito destinos em paralelo, mantendo checks do mesmo endereço sequenciais. Lotes e flushes do mesmo use case são serializados. Não paralelizar indiscriminadamente por quantidade de checks.
- A persistência de resultados permanece serializada; erro de Append interrompe o lote e é propagado. Flush envia no máximo oito lotes e só confirma itens após envio aceito, mantendo o contrato existente. Backlog de oito lotes suspende fetch de rotina até drenar; comandos explícitos mantêm seu caminho.
- GET customizado normaliza o ponto inicial somente na chave usada para casar resposta e especificação; payload/OIDs originais e metadados permanecem compatíveis.
- Sem buckets/tabelas/logs persistentes novos ou limpeza adicional. Limites não substituem dimensionamento: medir bytes, tempo e recorrência no piloto.
- Rollback: artefato assinado anterior e limite Web cinco; preservar dados. Publicação/piloto ainda pendentes.

### DEC-20260929-01 - Checkout principal como ambiente único de trabalho

- Status: aceita
- Contexto: checkouts, worktrees e clones auxiliares aumentam o risco de trabalho exclusivo, divergência de branch, evidência esquecida e remoção prematura.
- Decisao: usar somente o checkout principal definido em `PATHS.toml`. Worktree, clone auxiliar, checkout adicional ou nova branch no checkout principal exigem autorização explícita do usuário. Até essa autorização, o trabalho continua na branch atual. A remoção de um checkout auxiliar só pode ser concluída após inventário e prova de que alterações, arquivos novos, commits e evidências válidas estão consolidados na branch principal oficial.
- Alternativas consideradas: permitir worktrees por padrão ou tratar checkout auxiliar limpo como descartável sem comparar commits e artefatos.
- Consequencias: o fluxo reduz paralelismo implícito e exige uma verificação objetiva antes de qualquer saneamento. Worktrees comuns usam o mecanismo oficial do Git; worktrees gerenciados pelo Codex usam a ferramenta própria; branches não são apagadas como efeito colateral da remoção.
- Impacto em testes: mudança operacional e documental; exige revisão de diff e `./check.sh` quando aplicada junto de saneamento ou fechamento relevante.
- Impacto em rollback: não afeta runtime nem dados. Uma exceção futura deve ser autorizada explicitamente e registrada quando alterar permanentemente esta política.
- Como reverter: substituir esta decisão por nova decisão aceita e atualizar `QUALITY_ROADMAP.md` de forma consistente.

### DEC-20261001-01 - Agentless usa a mesma identidade efêmera dos controles do agente

- Status: aceita
- Contexto: clientes com identidade estrita rejeitam jobs e observações Agentless quando apenas o token é enviado.
- Decisao: gerar `X-Agent-Identity` por requisição no `AgentlessHubClient`, junto com `Authorization`, seguindo o contrato já adotado pelos clientes de controle.
- Alternativas consideradas: relaxar a política no backend ou reutilizar uma claim fixa. Ambas reduzem a segurança ou voltam a expirar em processos long-running.
- Impacto: HUBs provisionados conseguem operar Agentless sob identidade estrita sem mudança de banco ou payload.
- Rollback: reinstalar o artefato assinado anterior; o backend permanece compatível.

## 16/10/2026 — pré-verificação explícita para atualização em lote

Reutilizar o inspector existente com flag booleana estrita `update_readiness=true`,
retornando somente contrato `aiceberg-agent-update-readiness.v1`, booleanos, versões,
plataforma, horário UTC e limitações conhecidas. Não chamar o snapshot amplo nessa
modalidade para evitar coletar dados alheios e limpar automaticamente estado pendente.
Nenhum download, restart, alteração de config ou aplicação ocorre durante a inspeção.

A pré-verificação usa os probes existentes de staging/instalação e exige launcher e
apply oficiais, gerenciador de serviço, autorização não interativa e ausência de update
pendente. Consulta `sudo -n -l` limitada a3s; Windows consulta elevação por PowerShell
não interativo limitado a3s. Configuração deve ser conhecida e permanecer igual durante
o probe. Mudança posterior será recusada no Web por versão/CAS antes do envio.

Ausência de evidência estruturada em agentes legados não é sucesso. Precisam de
preparação pelo instalador oficial. macOS ainda precisa de scripts launchd e validação
nativa antes de ser considerado pronto para atualizar serviços. Rollback remove o uso
da flag na central, preserva o inspector normal e o fluxo individual existente.

## DEC-20261016-02 — updater macOS por launchd com diretório dedicado

O candidato usa `/Library/AIceberg` com propriedade root e daemon launchd oficial.
Não reutiliza caminhos do Homebrew, sudo genérico, systemd nem shell remoto arbitrário.
O updater roda em job separado para sobreviver à parada do agente; extrai apenas o
conteúdo do binário esperado e exige hash antes de trocar. Health local confirma a
versão alvo; falha restaura a versão anterior e mantém resultado de falha para o Web.
Instalações antigas exigem preparação. Testes isolados não certificam apply físico.
Rollback preserva binários anteriores, configuração e dados; política remota pode
ser desativada sem interromper a coleta.

### DEC-20261104-01 - Retomada limitada da outbox do HUB após progresso

- Status: implementada localmente para BUG-20261103-01/PKG-33; piloto pendente.
- Contexto: recuperar disco/banco/auth não removeu o atraso residual. O agente
  conserva15s entre ciclos, mesmo com ACK e trabalho ainda não despachado/lote cheio.
- Decisão: uma próxima execução em1s somente HUB habilitado, ACK positivo e
  indício de backlog; sem progresso, cancelamento ou lote pequeno completo,
  manter o timer. Não criar outro worker nem alterar concorrência8/janela8s.
- Preservação: ACK/idempotência/auth/identidade/rota/cooldown mantidos; pruning
  não ganha frequência com os ciclos adicionais. Sem limpeza/replay/novo storage.
- Evidência: last_read_batch/last_deferred distinguem trabalho lido/não iniciado
  de last_retained. Inteiros no snapshot/log existente, sem payload/segredo,
  nova tabela ou retenção; rotação anterior permanece.
- Alternativas: aumentar concorrência/timeout ou antecipar todo ciclo; rejeitadas
  por carga simultânea, bloqueio do loop e tentativas agressivas sem progresso.
- Rollback: HUB_OUTBOX_CATCHUP_ENABLED=false ou binário anterior assinado,
  preservando outbox/configuração. Nenhum update/push autorizado nesta etapa.
- Risco: maior utilização da API enquanto houver backlog/progresso. Piloto mede
  ACK/idade, Agentless/coletas/relays e CPU/I/O/API; local não prova normalização.
- Validação: docs/evidence/hub-outbox-catchup-20261103.md e TESTES.md.

### DEC-20261104-02 - Worker de envio acordado pela gravação no HUB

- Contexto: o usuário pediu envio por chegada; o receiver HTTP já é concorrente,
  mas o flush inline depende do timer e ocupa o loop de coleta enquanto envia.
- Decisão: sinalizar depois de Push bem-sucedido para um worker único do HUB.
  Canal1coalesce rajadas; main/oslogs mantêm dono único, ACK e limites anteriores.
  Fallback periódico/backlog/cooldown permanecem; sem goroutine por envelope.
- Concorrência: own config do ingest volta para o loop principal junto deconfig-sync;
  relay config usa PendingConfigStore. Contexto filho cancela listener/worker;
  retorno deRun aguarda envio em curso e preserva os demais itens.
- Observabilidade: flag aditiva no inspector, métricas/logs existentes; sem
  payload/token emlogs, nova tabela, storage ou retenção. Piloto mede volume/I/O.
- Alternativas: POST síncrono no receiver ou worker por chegada; rejeitadas por
  acoplar aceite à API e por concorrência/requisições sem limite. Apenas reduzir
  o timer não remove o bloqueio do loop principal nem reage a cada recebimento.
- Rollback: HUB_OUTBOX_ASYNC_ENABLED=false retorna ao inline610fead;
  HUB_OUTBOX_CATCHUP_ENABLED permanece independente. Fila/config preservadas.
- Gate: correção local, sem push/artefato oficial/update. Piloto produtivo precisa
  de autorização e evidência de Agentless/coletas/relays/carga/idade real.
- Validação: docs/evidence/hub-outbox-arrival-worker-20261104.md e TESTES.md.


### DEC-20261104-OUTBOX-DURABLE-BATCH — reduzir commits sem enfraquecer persistência

Agrupar somente Push/ACK concorrentes do HUB por bbolt.Batch, limitado a 64 callbacks/5 ms, com validação de capacidade dentro da transação. Callbacks só alteram a transação e toleram repetição após erro vizinho. Não usar NoSync ou NoFreelistSync; manter formato/retenção/ACK e versões da biblioteca. A opção somente HUB tem opt-out; rollback assinado reabre o arquivo com construtor anterior. Benchmark mede páginas/operações e tempo, sem afirmar redução produtiva de CPU. Evidência e gates: docs/evidence/hub-durable-write-batching-local-20261104.md.

### DEC-20261104-OUTBOX-FREELIST — reduzir amplificação sem omitir fsync dos dados

Somente HUB usa a opção existente NoFreelistSync do bbolt1.3.7 para não regravar o índice reconstruível de páginas livres em cada commit. NoSync permanece false; páginas de dados e metadados continuam fsync antes de Push/ACK retornar. O formato bbolt é preservado e a biblioteca anterior reconstrói a freelist ao abrir, ao custo de percorrer as páginas alcançáveis. Não compactar, truncar ou limpar o arquivo para reduzir I/O. Opt-out independente HUB_OUTBOX_FREELIST_REBUILD_ENABLED=false e rollback0.8.63 preservam os envelopes. Benchmarks Linux sintéticos qualificam alocação/CPU, não capacidade do HUB produtivo; publicação/piloto específicos permanecem obrigatórios. O normalizador de logs ignora outras rotas antes de serializar; tamanho e codificação seguem validados na divisão/envio de requisições, sem mudar ACK, identidade ou cooldown.

### DEC-20261104-OUTBOX-RAW-RELAY — JSON opaco e envio independente no relay

HUB_OUTBOX_RAW_BODY_ENABLED controla somenteHUB: valida JSON/routing e conserva Body como RawMessage com bytes próprios na recepção/Bolt/forwarding. Não mudar formato do arquivo, ACK, identidade, autenticação ou limites HTTP. RELAY_OUTBOX_ASYNC_ENABLED controla somenteRelay e reutiliza o worker único sinalizado após persistência; aplicação de configuração própria continua no loop principal. Direct permanece síncrono; coalescência, timeout, cooldown e pruning na cadência normal permanecem. Retomada curta só com progresso/lote cheio. Não criar outra thread por frame.

O HUB sobrescreve meta.hub_received_at_unix_ms com relógio local depois do parse e antes da persistência, preservando ts_unix_ms original. Serve para diagnóstico do salto, não autenticação ou ordenação; um retry marca a nova recepção. O campo é preservado no raw_json já existente e segue sua retenção, sem tabela/log novo. cpu_time_sec adiciona contador de CPU para deltas do mesmoPID; não redefinir cpu_percent médio de vida. Rollback por flags/reinício autorizado ou pacotes anteriores; manter filas. Piloto em duas etapas:HUB84 comRelay124 antigo para medir o salto; depois somenteRelay124. Ganho local não comprova origem dos49s nem SLA produtivo.


### DEC-20261106-02 — Entrega Agentless sem reconstruir outbox

PKG-49: política de domínio isolada em entities/agentless_delivery, adaptada pelo
repository/ports opcionais aos stores memória/Bolt; flush continua único sob lock.
Ler uma cabeça por check/segmento/coleta para não ultrapassar partes/final; três posições
privilegiam fast recente, a quarta serve o mais antigo. Ordenar coleções por início
conhecido/observação e partes por sequência quando comparáveis. Registros legados
sem início continuam elegíveis pela data/ID, sem reconstrução histórica. Seleção
Bolt projeta só metadados no scan limitado pela capacidade configurada e lê payload
só dos escolhidos; duas ordenações, sem sort repetido por posição nem índice novo.

Opt-in local AGENTLESS_DELIVERY_PRIORITY=false por padrão. Adapter desconhecido
recusa opt-in em vez de fingir prioridade; flag false restaura o caminho existente.
O mesmo limite de oito tentativas cobre splits: somente recusa de payload e todos
os itens com dedupe permitem bisseção; stream rejeitado permanece pendente e não
libera final. Resposta200 parcial ou saved divergente não permite ACK total.
Status=ok legado permanece compatível; corpo vazio/malformado é ambíguo e retém
lote. Auth/rate limit/falha geral/rede/timeout interrompem ciclo sem contornar
cadência/backpressure. Sem corpo de resposta em erro. ACK só após confirmação;
erro no ACK também para. Não apagar, compactar, descartar ou converter registros.

Contrato por tentativa `delivery_timing/agentless_delivery_v1`, timestamps RFC3339
UTC. Marcar envio sem mutar payload/observação persistidos; retry preserva coleta,
IDs e dedupe. Web descarta marcos de servidor forjados e mede save antes de commit,
com etapas locais separadas das estimativas HUB/Web (offset não aferido). Sem
parsers legados globais, alteração de outros produtores ou comprovação automática
de120s. Logs existentes com rotação/retenção atuais; sem nova estrutura persistida.

Risco: scan cresce com backlog; benchmark sintético qualifica custo local, não SLA
ou capacidade instalada. Ativação gradual após publicar Web/agente compatíveis e
medir no HUB autorizado. Rollback por false e reversão coordenada de commits,
sem perda de backlog. Homologação e comprovação do SLA ficam independentes.

O resultado parcial inclui failure_class: payload permite isolamento, service
interrompe o ciclo. Consumidor novo trata parcial sem classe (Web legado) como
indeterminada e para; não deduz classe a partir de mensagens livres de erro.

Prioridade entre coletas exige proteger a projeção Web: lock atual do check
por id/cliente/ativo dentro da transação, refresh dos counters e comparação
do fim em UTC com micros. Observação antiga continua sujeita à retenção já
existente, mas não regride estado/binding/threshold nem perfil vendor. Falta de
marco ou origem mais de1800s à frente da recepção não fixa estado futuro; manter
a data original na observação. O limite é o mesmo do guard legado, aplicado
sem corrigir horário por hipótese. Registros sem identidade de coleta no agente
continuam conservadoramente agrupados por check/segmento. Rollback preferencial
é a flag; reversão de código deve preservar a correção de ACK200parcial.

## DEC-20261108-01 — Diagnóstico de configuração e limites de estado

PKG-134 em implementação: reusar ConfigSync/prefs/retry e config-report, sem novo
worker de rede. Espera de aplicação por digest estável (assinatura/tempos excluídos)
independe de buscar configuração nova e de entregar relatório. Ingest próprio
usa o mesmo controle, sem rede no callback. Última prefs em memória só muda após
a escrita. Escrita/leitura limitadas usam diretórios ancorados: descritores
O_NOFOLLOW em Linux/macOS, handles sem compartilhamento de exclusão em Windows;
recusar links/reparse points e conflito com prefs/outbox. Somente temporários
criados pela própria operação são limpos; conflitos existentes não são removidos.

Estado mínimo em CONFIG_FAILURE_STATE_PATH; config.Load prefere cache do usuário
por padrão, separado de prefs. Indisponível/corrompido: memória limitada e durabilidade
explicitamente degradada; preservar arquivo inválido.32condições/64recibos pendentes/
128KiB, resolvidos30dias; contadores saturados. Em capacidade, descartar primeiro
summary pendente ou o recibo mais antigo, contando perda explicitamente em métrica.
Isso limita recursos durante indisponibilidade prolongada; não promete histórico
ilimitado. Contagens podem perder até1min no crash, recibos têm checkpoint próprio;
retry reutiliza identidade persistida. Métricas sem rótulos de agente/caminho/hash.

Web conserva política central e recibo transacional em atividade_evento. Guard
Runtime API-006 envia diagnostic ao PHP antes de efeitos Go; consumidor compatível
precede produtor. Nenhum SQL/corte/ownership novo. Reversão deve preservar histórico,
prefs/estado/outbox e compatibilidade de encaminhamento; sem exclusão de dados.
Publicação, homologação e piloto continuam gates próprios não executados.

## DEC-20261108-PKG134-BUILD-TRUST — toolchain e scanner do artefato final

O build0.8.67 usou Go1.25.4 do ambiente, embora os testes passassem. Trivy
rootfs do binário identificou componentes antigos (incluindo stdlib/x/net);
um scan filesystem com zero alvos não comprova segurança de binário Go. Fixar
Go1.26.10 e x/net0.62.0/requisitos mínimos e publicar0.8.68, sem substituir67.
Scanner local oficial verificado por Cosign/SHA; exigir alvo gobinary reconhecido
e zero HIGH/CRITICAL no artefato final antes de assinar/distribuir ao piloto.
Não representa prova de exploração dos achados; nenhuma exceção/VEX adicionada.

Lint1.62.2/Go1.25 não suporta o alvo novo. Usar golangci-lint2.10.1 (Go1.26
suportado desde2.9; correção buildssa em2.10.1), path de módulo v2 e cache por
versão da ferramenta/toolchain. Compilar o linter com o mesmo GOVERSION do
projeto; preservar cache anterior e verificações padrão, sem skip de gate.
Fonte:https://github.com/golangci/golangci-lint/blob/main/CHANGELOG.md.

Rollback preserva os pacotes/backup/configuração/outbox e escolhe release
assinada compatível; voltar a componentes sinalizados exige avaliação explícita
de segurança e não é retorno preferencial. Não altera contrato/API/coletores.

A configuração v2 foi gerada pelo migrate oficial a partir dos defaults v1: os
presets/std-error-handling e exclusão de código gerado preservam a política
anterior, não são exceções de CVE. Novos oito avisos de quickfix foram corrigidos
por equivalências mecânicas (De Morgan, Fprint e switches), sem desabilitar QF.
Revisar diff e testar updater, runtime snapshot, logger e contadores de rede.
networkcapture permanece dívida estrutural preexistente: a mudança de sintaxe
não adiciona responsabilidade; futura separação incremental de merge/contadores
deve preservar fixtures e contrato de fluxo, fora desta entrega de build.
Fonte:https://golangci-lint.run/docs/product/migration-guide/.

## DEC-20261117-01 — suporte limitado do próprio serviço

Ligar SupportFlare no bootstrap com produtor de infraestrutura independente do
executor e fonte fixa por SO. Limitar memória/tempo, ocultar linhas sensíveis e
retornar falta de capacidade/erro em vez de sucesso por snapshot. Reutilizar o
canal e a redação compartilhada entre evidência do executor e coletor. Não aceitar
path/comando vindo de payload, nem coletar logs gerais do host. Sem novo daemon,
cache de conteúdo ou fila. Reverter commit/pacote preserva dados/config/outbox.
Linux/Windows têm implementação; pilotos nativos e publicação são gates separados.

DEC-20261118-SUPPORT-PROCESS-LOG: coletor limitado não recebe acesso amplo ao
journal por conveniência. Se fonte do SO falhar, bootstrap pode usar buffer volátil
redigido do logger real do próprio processo, com16KiB/100entradas/1h. A evidência
preserva permission_denied/missing do SO e identifica fonte process_log/degraded.
Não persistir novo log, buscar arquivos arbitrários, mudar grupos ou fingir journal.
Rollback usa versão assinada anterior e perde apenas o buffer volátil, não outbox.

## DEC-20261119-SAMPLE-CONTRACT

Projeção pura da observação existente: identidade por cliente/ativo/check/métrica, independente de executor, e lacunas unknown/null. Domínio sem transporte/infra; adapter na plataforma não recolhe nem altera outbox/payload. Contrato coordenado e rollback: Web docs/contracts/monitoring-samples-v1.md. Não há emissão canônica automática. Titular autorizou candidata assinada e atualização restrita SADA para viabilizar testes reais sem terminal externo, mantendo promoção geral condicionada à prova física.

## DEC-20261119-SNMP-V1-PILOT

SNMPv1 explícito em candidata0.8.71-rc.1: GET unitário e GETNEXT com admissão compartilhada, deadline/cancelamento/cadência/teto e dados ausentes sem zero. Sensor padrão somente em probe opt-in, com ASN/metadados/estado/idade; precisão negativa permanece unknown. Comparação de versão separada da configuração e corrigida para prerelease→final sem force. Preservar rotinas/outbox/contratos legados; não implementar shell, delegação sem lease ou runner genérico neste incremento. Política e rollback coordenados: Web docs/operations/snmp-v1-sensor-pilot.md.

## DEC-20261119-AGENTLESS-COMMAND-WAIT — prioridade manual limitada

Após três recusas reais skipped_busy no HUB84, reservar apenas um comando manual pendente e aguardar o batch atual dentro do mesmo deadline. Novos polls cedem o slot; não há coleta paralela, interrupção, fila ilimitada ou liberação de lock alheio na expiração. Segundo comando mantém busy. Mutex protege reserva e admissão da rotina; atomic busy existente preserva integração atual de recuperação. Rollback por candidata assinada anterior, sem alterar fila/credenciais/checks. Parsing de comando extraído sem alteração funcional para reduzir app.go.

## DEC-20261120-SNMP-BASIC-PROBE

Disponibilidade SNMP separada da temperatura opcional. GET único de OID fixo,
sem WALK, sem retry e erro bruto. Contadores de datagramas medem I/O, resposta
SNMP exige decode/version/PDU compatíveis, valor exige ASN/faixa válidos; timeout
não identifica comunidade inválida. Reusar runner e envelope diagnóstico sem
telemetria operacional. Rollback pela candidata anterior, mantendo estado.

## DEC-20261120-RELAY-SNMP-DIAGNOSTIC

Sondagem manual e não autoritativa antecede HA/assignment. Reusar canal tipado
com referência de execução, fetch restrito e HMAC do parent sem transportar token
do HUB. Um GET fixo com lease/TTL; sem rotina no relay ou acesso cloud direto.
Resultado vai a Bolt exclusivo, sem job/credencial, e só sai após ACK explícito
da API através do HUB. Reinício não repete GET; falha preserva resultado e usa
backoff15–240s. Sem Bolt, recusar antes do fetch. Retenção: ACK remove, teto50MiB
bloqueia sem descarte; recusas persistentes requerem reconciliação. Controle
positivo é explícito e não se apresenta como failover. Rollback e limites no
runbook Web docs/operations/relay-snmp-probe-pilot.md. PKG-120 permanece parcial.

## DEC-20261120-MONITORING-DEFINITION-BOUNDARY

Definições de itens são um contrato inerte no domínio monitoring, validado contra
cliente/ativo/checks fornecidos pelo chamador autorizado. Identidade independe do
executor; tipo, unidade, retenção, frescor e DAG têm limites explícitos. O adapter
SNMP descreve a projeção atual e não habilita coleta ou transporte. Templates,
macros, pipelines e integração persistente permanecem em lotes próprios.
Durante a recuperação concorrente de logs, mudanças Web/Runtime ficam em patches
revisáveis fora dos checkouts; código/fixtures/testes e manifests são preservados,
sem branch/worktree novos, deploy ou mutação privada. Isso evita misturar commits
e inventários sem abrir mão da validação prévia PHP/Go. Rollback remove somente
arquivos/hunks novos; aplicação exige revalidar bases, contratos e checks globais.

## DEC-20261121-01 — definição e amostras na coleta SNMP existente

Usar o domínio monitoring antes da projeção da mesma observação; emitir extensão
opcional superior, mantendo payload bruto/identidade/outbox/ACK. Servidor segue
autoridade e recompõe por check. Falha da extensão omite metadado sem descartar
coleta legada. Parciais ganham qualidade própria após fixar o estado do segmento;
diagnóstico não alimenta série de rotina. Rollback volta ao binário anterior.


### DEC-20261122-MONITORING-PIPELINE-CORE

Execução básica fica no domínio Go espelhado Agent/Runtime; PHP somente valida
artefato e consome registros canônicos. Evita um segundo interpretador e catálogo.
Autoridade externa fixa bytes SHA256, revisão e vínculo da configuração/itens;
artefato não escolhe permissões, orçamento ou latest. Estágios locais distintos
impedem aplicar acidentalmente o resultado como entrada. Arredondamento não pode
esconder fração em integer; operações partem de IEEE finitos com verificação
racional limitada. Falha de valor vira unknown/null com trace sem conteúdo;
falha global não emite resultado parcial. Núcleo sem I/O/estado nem ativação;
integração, capacidade, publicação e aceite físico ficam no item14. Rollback
retira componentes não conectados sem tocar históricos/filas/coletas existentes.


## DEC-20261123-STORAGE-PRESSURE

Contraparte de WebPKG-143: contabilidade passiva de armazenamento, sem usar espaço ocupado como performance. PSI,IOwait,latência/fila/pendentes e processos bloqueados têm unidades/proveniência; amostra inválida não vira zero. Mesmo contrato e catálogo determinístico PHP/Go, sem necessidade de IA para espera MegaRAID. Histórico do Web reutiliza estruturas existentes e exceção explícita24h por cliente/agente. Sem publicação nesta decisão; rollback reverte só o incremento e preserva outbox/logs/contenção.

## DEC-20261125-OUTBOX-ACCOUNTING — totais duráveis sem scan por operação

Manter contagem/bytes em bucket auxiliar interno com valor de16bytes, na mesma transação das gravações/ACK/substituições/retenção já existentes. Reconstruir integralmente uma vez em cada abertura: binário anterior pode ignorar o bucket e continuar usando o formato original; nova abertura corrige totais após rollback. Não manter cache mutável fora da transação, pois callbacks Batch podem repetir/abortar. Fsync, capacidade, política de retenção, identidade e confirmação remota permanecem. Teste compara totais com varredura real, cobre concorrência, overwrite, ACK idempotente, capacidade recusada, substituição e escrita por versão antiga.

## DEC-20261125-VERIFIED-RELAY-BATCH — agrupar sem substituir a identidade do relay

Somente HUB normaliza a chave de agrupamento de claims v1 individualmente verificados porHMAC usando a mesma credencial original. Cliente/agente/instalação/host e rota permanecem fronteiras; nonce/issued_at podem variar dentro da validade já aceita no PHP/Go(7dias). Nenhum claim é assinado/forjado pelo HUB; o cabeçalho escolhido é original e válido. Dados duráveis mantêm cabeçalhos/IDs/horários; apenas a cópia de envio usa o cabeçalho escolhido. Claims desconhecidos/malformados/semprova não são agrupados. Backoff por sujeito/credencial/rota permanece estável entre nonces e respeita401/Retry-After. Transporte mantém limite8MiB,concorrência8,janela8s,ACK e ordem. last_input_groups/last_dispatch_groups são inteiros aditivos no inspector. Rollback assinado para0.8.72-rc.3 preserva filas e devolve agrupamento legado.

### Sujeito legado de agrupamento —26/11/2026

IDs opcionais seguem o contrato PHP já existente;ausência não vira zero na assinatura. Token original,host/instalação e IDs presentes delimitam o sujeito;sem sujeito estável ou HMAC inválido mantém separação original. Contagens transitórias dos motivos reutilizam inspector,outbox e retenção existentes;nenhum dado bruto é persistido. Rollbackrc.4 preserva toda outbox.

## DEC-20261128-01 — Fonte Linux do inventário de segurança

A captura usa os gestores nativos em diretórios do host, com prazo de cinco
segundos por origem, limite de quatro MiB de saída e conferência da base
antes e depois da consulta. A habilitação exige a autorização de coleta e
preserva a trava local de pacotes. A chave de instalação usa origem, nome
nativo e arquitetura. Famílias conhecidas de kernel que mantêm versões em
paralelo usam também o EVR. Uma identidade ambígua torna a cobertura
parcial, preservando presença anterior no consumidor. Os rótulos de SAPI
identificam pacotes de distribuição conhecidos. A inspeção de processos,
containers e instalações portáteis depende de fontes próprias.

A captura fica fora dos snapshots de métricas e compartilha apenas a
leitura limitada do processo de consulta com a descoberta de remoções.
A ativação e o rollback da futura captura agendada usam a política de
inventário e preservam a coleta legada.

## DEC-20261128-02 — Checkpoint do produtor de inventário

Cada vínculo autorizado mantém um checkpoint Bolt próprio, com a presença
aceita e uma coleção em trânsito. O ciclo tenta entregar o pendente antes
de voltar a consultar os gestores de pacotes. Revisão e páginas são
persistidas juntas. A confirmação terminal atualiza a presença somente
para uma coleção completa. Falha de entrega conserva páginas e digest.
A observação parcial consome revisão sem substituir presença. A próxima
captura completa usa baseline se a sequência estiver interrompida.

Reabrir o estado exige o mesmo vínculo de cliente, agente, ativo,
superfície e geração. Perda do arquivo ou conflito de revisão exige
reconciliação no plano de controle. O transporte exige HTTPS verificado,
usa a identidade do Agente e conserva a rota exclusiva do HUB no modo
relay. No rollback do futuro worker, parar o ciclo e manter o checkpoint
para retomar a coleção ou substituir a geração autorizada.

## DEC-20261128-03 — Agendamento do inventário Linux

O bootstrap executa o ciclo Linux fora do loop de métricas, com fase
inicial distribuída. Cada rodada revalida o plano autorizado e processa
até quatro vínculos por dois minutos. No ciclo normal, a consulta de
pacotes ocorre até uma vez por hora por superfície. O checkpoint registra a última
observação, inclusive quando a presença permaneceu igual. Após oito horas
sem alteração, um delta vazio atualiza o frescor. Falha de rede mantém
as páginas e volta ao envio antes de executar outra coleta.

Ativar somente com os opt-ins locais do worker e da coleta de pacotes.
O Web controla os vínculos e a geração, e o caminho do relay permanece
exclusivo pelo HUB. Os arquivos da geração anterior ficam disponíveis
para auditoria e recuperação autorizada. O rollback para a rotina antiga
desliga o worker e preserva os checkpoints.

## DEC-20261128-04 — Encaminhamento do inventário pelo HUB

O relay conserva sua credencial e identidade no Web. O HUB assina método,
rota, consulta, identidade, autorização, reivindicação e corpo. O Web
confere o HUB pai ativo sob trava do cadastro. O proxy fica desabilitado
por padrão e aceita somente as três rotas do inventário. Para terminação
TLS no mesmo host do HUB, a confiança no marcador HTTPS exige opt-in,
listener em loopback e peer em loopback. Reverter desabilita as rotas e
mantém as páginas pendentes no checkpoint.

## DEC-20261128-05 — Registro do Windows no inventário de segurança

A superfície host do Windows usa somente os registros de desinstalação do
HKLM. A identidade deriva do hash da vista e da subchave. A captura envia
nome, versão e editor, relata arquitetura e build do host, e mantém a
arquitetura binária da instalação como desconhecida. A captura é somente
leitura, sem expandir variáveis ou consultar comandos de desinstalação.
O prazo é de cinco segundos e a enumeração é limitada por vista. Chaves
mudando durante a leitura, metadados inválidos e vistas indisponíveis
impedem uma coleta completa. No ARM64, a vista de 32 bits depende da
arquitetura do processo e a cobertura permanece incompleta.

O ciclo mantém as mesmas autorizações locais e remotas do Linux. A
cobertura se aplica a registros de aplicações no escopo do HKLM. Outros
perfis de usuário, PHP portátil, processos ativos e containers exigem
fontes próprias. O rollback desliga o ciclo e mantém os checkpoints.

## DEC-20261128-06 — Observação de executáveis PHP no Linux

A superfície php_runtime observa executáveis PHP reconhecidos em processos
do mesmo namespace de montagem e raiz do Agente. Usa o arquivo apontado
pelo procfs, incluindo o executável ainda aberto após substituição. Lê o
marcador de versão gravado no ELF e o tipo de máquina. A classe de SAPI
vem do nome canônico do executável, sujeita à homologação por SAPI.
A identidade combina caminho e conteúdo em hash local. A coleta envia
somente hash, nome canônico, versão, arquitetura e classe de SAPI.
Nenhum binário encontrado é executado. O orçamento usa cinco segundos,
8.192 entradas, 32 MiB por executável e 64 MiB por ciclo.

A observação se limita a executáveis reconhecidos no escopo visível do
Agente. Módulos Apache, binários renomeados, outros namespaces, Windows
e exposição externa têm critérios de cobertura próprios. Erro de acesso,
limite ou versão sem evidência impede uma coleção completa. O Web mantém
o vínculo opt-in por superfície e o ciclo deixa a coleta legada intacta.

## DEC-20261128-07 — Superfície Docker do inventário de segurança

O vínculo container_inventory/docker tem geração e projeção próprias.
O Agente requer os opt-ins locais do inventário e a permissão adicional
do Docker. Consulta somente GET /containers/json no socket configurado
localmente, com cinco segundos, 500 registros e quatro MiB. Usa a
referência canônica do repositório, o manifesto da plataforma e o hash
do ID do container. Registros fora do escopo ativo são ignorados.
Config digest sem manifesto declara cobertura incompleta e mantém o
conjunto aceito. O Agente não coleta labels, nomes dos containers,
comandos ou mounts para a projeção.

Mudança de daemon exige revisão do vínculo e de sua geração. O namespace
do vínculo representa o daemon Docker local, com o mesmo isolamento por
cliente, Agente e ativo do inventário. Docker configurado assim prova a
presença do manifesto. Software no filesystem do container, PHP em
execução dentro do container e namespaces de containerd/Kubernetes
requerem coleta própria. Rollback desabilita o opt-in e preserva o estado.

## Superfície containerd do inventário de segurança

A unidade de autorização é `container_inventory/containerd.<namespace>`.
O namespace autorizado precisa coincidir com a configuração local, pois
reutilizar um vínculo em outro namespace poderia retirar as presenças
anteriores indevidamente. O caminho consulta tarefas, contêineres e
conteúdo exclusivamente pelo socket local. Um manifesto imutável e sua
configuração precisam ter o SHA-256 conferido para a imagem entrar na
observação de presença. A cobertura incompleta preserva a projeção.

## Agendamento por mudança da base de pacotes Linux

O worker usa os metadados locais das bases suportadas de dpkg e RPM
para antecipar uma coleta autorizada. O debounce é de dois minutos
desde a última mudança. O checkpoint de observação evita que o Agente
repita a mesma coleta depois de reiniciar. A consulta completa
existente é quem confirma presença, remoção e cobertura. Retentativas
de entrega mantêm a prioridade e o próprio intervalo. Fontes sem
metadados de base confiáveis seguem o agendamento periódico.

## DEC-20261206-01 — Limite de bundles do runner de navegador

O runner aceita até 2 MiB por resposta para scripts e estilos
classificados pelo Chromium. Os bundles medidos no login do Inspect HML
têm 1.719.462 e 1.481.998 bytes. Documentos e demais tipos continuam com
1 MiB por resposta. Todos os corpos compartilham o teto de 8 MiB, com
quatro requisições simultâneas e validação da mesma origem, do IP e do TLS.
O rollback pode usar o runner anterior e retomar um alvo compatível com
o limite de 1 MiB.

## DEC-20261207-01 — Processo dedicado à prévia de extensão

O HUB valida a autoridade, a assinatura e o escopo antes de acionar o
modo de prévia do próprio executável do Agente. Cada execução usa um
subprocesso com entrada e saída limitadas por pipe. Ele recebe o WASM,
a amostra e os limites, com ambiente do Agente e credenciais fora do
protocolo. O subprocesso inicia antes do carregamento da configuração,
aplica o sandbox existente e termina após uma resposta.

O processo do HUB mantém o circuito por revisão e ativo e valida as
amostras antes de devolver o resultado pelo canal existente. Se o
subprocesso falhar, o HUB envia a recusa enquanto a concessão estiver
vigente. O rollback usa a versão anterior do Agente e, se necessário,
desabilita a emissão da prévia no recorte enquanto a combinação de
versões é conferida.

## DEC-20261230-01 — Envio explícito da API-010

A migração do Runtime precisa de um consumidor HTTP verificável. O adaptador aceita uma observação pronta com ID opaco, instante, estado e CPU. Ele usa o token e a identidade assinada do agente em HTTPS validado com destino fixo. Não inicia captura, agendador ou envio periódico. O HUB envia apenas sua própria amostra. O relay recusa o envio para impedir saída direta.

O ID acompanha as tentativas. Só há confirmação de armazenamento quando o recibo identifica o agente, cliente e envelope esperados. Funcionalidade desligada devolve falso sem erro. Resposta inválida ou indisponível exige decisão do chamador. Para reverter, retirar a chamada explícita ou usar a versão anterior do adaptador.
