[![Reliability Rating](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=reliability_rating)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Quality Gate Status](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=alert_status)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Lines of Code](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=ncloc)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Coverage](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=coverage)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)
[![Maintainability Rating](https://sonarcloud.io/api/project_badges/measure?project=colibri-project-dev_colibri-sdk-go&metric=sqale_rating)](https://sonarcloud.io/summary/new_code?id=colibri-project-dev_colibri-sdk-go)

Disponível em: [Inglês](README.md) | [Português](README.pt-BR.md)

# colibri-sdk-go

Uma biblioteca abrangente para desenvolvimento de aplicações Go com suporte para diversos serviços e funcionalidades.

## Sumário

* [Introdução](#introdução)
* [Status do Projeto](#status-do-projeto)
* [Funcionalidades](#funcionalidades)
* [Instalação](#instalação)
* [Uso](#uso)
* [Contexto de autenticação](#contexto-de-autenticação)
* [Contribuições](#contribuições)
* [Licença](#licença)

## Introdução

O `colibri-sdk-go` é um conjunto de ferramentas e bibliotecas projetado para facilitar o desenvolvimento de aplicações Go robustas e escaláveis. O SDK fornece abstrações e implementações para diversos serviços e funcionalidades comuns, permitindo que os desenvolvedores se concentrem na lógica de negócios de suas aplicações.

## Status do Projeto

Em desenvolvimento ativo.

## Funcionalidades

O `colibri-sdk-go` oferece as seguintes funcionalidades:

### Base
- **cloud**: Integrações com serviços de nuvem
- **config**: Gerenciamento de configurações para diferentes ambientes
- **logging**: Sistema de logging flexível e extensível
- **monitoring**: Integração com ferramentas de monitoramento e observabilidade
- **observer**: Implementação do padrão Observer para graceful shutdown
- **security**: Funcionalidades relacionadas à segurança
- **test**: Utilitários para testes
- **transaction**: Gerenciamento de transações
- **types**: Tipos comuns utilizados em toda a biblioteca
- **validator**: Utilitários para validação de dados

### Banco de Dados
- **Cache**: Integração com bancos de dados de cache (como Redis)
- **SQL**: Acesso e gerenciamento de bancos de dados SQL

### Web
- **Cliente REST**: Cliente para consumo de APIs REST
- **Servidor REST**: Servidor para criação de APIs REST

### Outros
- **Mensageria**: Serviços de mensageria
- **Armazenamento**: Serviços de armazenamento
- **Injeção de Dependência**: Sistema de injeção de dependência

## Instalação

Para instalar o `colibri-sdk-go`, utilize o comando go get:

```bash
go get github.com/colibriproject-dev/colibri-sdk-go
```

## Uso

Para inicializar o SDK em sua aplicação:

```go
package main

import (
    "github.com/colibriproject-dev/colibri-sdk-go"
)

func main() {
    // Inicializa o SDK
    colibri.InitializeApp()

    // Sua aplicação aqui
}
```

## Contexto de autenticação

`security.AuthenticationContext` carrega o tenant e o usuário de uma requisição. O servidor
REST o preenche, os handlers o leem com `ctx.AuthenticationContext()`, e a mensageria o leva
do producer até o contexto recebido pelo consumer, onde
`security.GetAuthenticationContext(ctx)` o retorna. O cliente REST só o repassa quando
configurado para isso, veja [abaixo](#repasse-pelo-cliente-rest).

Rotas com o prefixo `AuthenticatedApi` (`/api/`) respondem 401 sem ele:

- **Padrão**: é lido dos headers `X-Tenant-Id` e `X-User-Id`, ambos obrigatórios. O SDK
  **confia nesses headers e não os verifica**, então só execute o serviço atrás de um gateway
  que autentique o chamador e os sobrescreva.
- **Customizado**: `restserver.CustomAuthMiddleware` substitui o padrão, por exemplo para
  validar um token. Ele roda em todas as rotas: um erro responde 401, e um contexto nil só é
  aceito fora de `/api/`.

### Repasse pelo cliente REST

Ative `PropagateAuthContext` para que o cliente envie o tenant e o usuário do `Ctx` da
requisição nos headers `X-Tenant-Id` e `X-User-Id`:

```go
client := restclient.NewRestClient(&restclient.RestClientConfig{
	Name:                 "school-service",
	BaseURL:              "http://school-service",
	PropagateAuthContext: true,
})
```

A opção vem **desligada por padrão**. Ative-a só em clientes de serviços internos, para que
esses ids nunca cheguem a APIs de terceiros.

- Sem contexto de autenticação, a requisição é enviada sem os headers. Valores vazios não são
  enviados.
- Um header definido em `Request.Headers` tem precedência, mesmo vazio.
- Os dois headers, inclusive os definidos em `Request.Headers`, são removidos quando um redirect
  sai do host e da porta originais.
- `Request.Cache` **não separa tenants nem usuários** por padrão, veja [abaixo](#cache-por-tenant-ou-usuário).

### Cache por tenant ou usuário

Um cache tem uma única entrada, compartilhada por todos os tenants e usuários. Se os dados
dependerem deles, escolha um escopo ao criá-lo:

```go
cacheDB.NewCache[Settings]("settings", time.Hour).PerTenant() // uma entrada por tenant
cacheDB.NewCache[Profile]("profile", time.Hour).PerUser()     // uma por tenant e usuário
```

Isso vale para o uso direto, para `sqlDB.NewCachedQuery` e para o `Request.Cache` do cliente REST.

- Os ids vêm do contexto de autenticação no `ctx` de cada operação. No cliente REST, o
  `X-Tenant-Id` e o `X-User-Id` definidos em `Request.Headers` têm precedência.
- `Del` remove só a entrada do tenant ou usuário do `ctx`.
- `PerTenant` exige um tenant, e `PerUser`, um usuário. Sem ele, as operações do cache retornam
  `cacheDB.ErrScopeWithoutIdentity`, enquanto o cliente REST e as queries com cache vão à origem
  sem usar o cache.

### Cache por requisição

A entrada de um cache também é compartilhada por todas as requisições que o usam, mesmo com outro
path. Para usar um cache em várias requisições do cliente REST, crie-o com `PerRequest`, sozinho
ou com um escopo:

```go
cache := cacheDB.NewCache[Course]("courses", time.Hour).PerTenant().PerRequest()

request := restclient.Request[Course, any]{
	Ctx: ctx, Client: client, HttpMethod: http.MethodGet, Path: "/courses/1", Cache: cache,
}
response := request.Call()
err := request.DelCache() // remove só a entrada desta requisição
```

- **Chave**: o método, a `BaseURL`, o path, a query e o body, guardados como um hash SHA-256. A
  query é comparada como foi escrita: `?a=1&b=2` e `?b=2&a=1` têm entradas diferentes.
- **Headers** não fazem parte da chave. Se a resposta depender de um deles, como
  `Accept-Language` ou `Authorization`, use caches com nomes diferentes.
- **Métodos**: qualquer método pode ser respondido pelo cache. Um `POST` ou `DELETE` encontrado
  nele **não é enviado**, então defina `Cache` só onde isso for desejado, como em uma requisição
  de token.
- **Resposta**: com ou sem `PerRequest`, uma resposta vinda do cache tem o status da original, e
  `FromCache()` é verdadeiro. Seus `Headers()` são nulos, porque não são guardados. Até a v0.2.10
  o status era sempre 304: troque as comparações com ele por `FromCache()`. As entradas gravadas
  por essas versões têm status 200 até expirarem.
- **Multipart**: essas requisições são sempre enviadas, sem usar o cache.
- **Invalidação**: `Request.DelCache` remove a entrada de uma requisição igual. Não há como
  remover as entradas de todas as requisições de uma vez: elas expiram com o TTL.
- **Uso direto**: `One`, `Many`, `Set` e `Del` retornam `cacheDB.ErrRequestRequired`, a menos que
  a entrada seja escolhida com `cache.WithRequest(partes...)`.
- **`sqlDB.NewCachedQuery`** não tem suporte: a query sempre vai ao banco.

## Cache indisponível

Com o Redis indisponível, o cliente REST e as queries com cache do `sqlDB` vão à origem, e o cache
volta a ser usado sozinho quando o Redis retorna.

- **Limite**: `CACHE_TIMEOUT_MS`, 500 por padrão, vale para cada etapa de uma operação: conectar,
  esperar uma conexão livre, gravar e ler. Uma operação é tentada no máximo duas vezes. Se o Redis
  costuma levar mais do que isso, como em entradas muito grandes, aumente o valor.
- **Circuit breaker**: após 3 falhas de conexão ou timeouts seguidos, `One`, `Many` e `Set`
  retornam `cacheDB.ErrUnavailable` por 10 segundos, sem esperar. Ele é compartilhado por todos os
  caches, e o log tem uma linha quando ele abre e outra quando o cache volta a ficar disponível.
- **`Del`** e `Request.DelCache` sempre tentam, e retornam um erro se falharem. **Trate-o**: a
  entrada antiga pode continuar no Redis e voltar a ser servida até o fim do TTL.
- **Contexto**: o prazo do `ctx` também limita as operações, e atingi-lo enquanto se espera o Redis
  conta como falha, mas cancelar o `ctx` não. Até o circuit breaker abrir, um prazo menor que os
  limites acima pode acabar antes da chamada à origem. Prazos curtos demais até para um Redis
  saudável também podem abri-lo.
- **Inicialização**: `cacheDB.Initialize` espera o Redis por até 5 segundos e, depois disso, encerra
  a aplicação.

## Retry do cliente REST

`RestClientConfig.Retries` define quantas tentativas extras uma chamada com falha recebe, e
`RetrySleepInSeconds`, a espera entre elas. Com `Retries: 2`, uma chamada que continua
falhando é feita 3 vezes.

- **Métodos**: só `GET`, `HEAD`, `OPTIONS` e `TRACE` são repetidos. `POST`, `PUT`, `PATCH`,
  `DELETE` e requisições multipart são sempre enviados uma única vez.
- **Falhas**: erros de transporte (como timeout ou conexão recusada, mesmo durante a leitura do
  corpo da resposta) e os status 408, 429, 500, 502, 503 e 504. Uma resposta completa com corpo
  inválido não é repetida, nem os erros que aconteceriam em toda tentativa: URL ou header
  inválido, certificado recusado, HTTPS em porta HTTP e excesso de redirects.
- **Limites**: as tentativas param quando o contexto da requisição termina ou o circuit
  breaker abre.

Cada tentativa tem seu próprio `Timeout`, então uma chamada pode levar até
`(Retries + 1) × Timeout + Retries × RetrySleepInSeconds`.

As tentativas se multiplicam em uma cadeia de serviços: com `Retries: 2` em dois deles, uma
chamada pode virar 9 no último. Prefira repetir em uma única camada e dê ao serviço chamador um
timeout maior que o ciclo completo acima; senão, o serviço chamado continua tentando depois que
o chamador desistiu.

## Circuit breaker do cliente REST

Cada `RestClient` tem um circuit breaker. Após 5 falhas seguidas ele abre por 10 segundos, e as
chamadas falham com `service not available` sem chegar ao servidor.

- **Conta como falha**: status 5xx ou ausência de resposta válida (erro de transporte ou sucesso
  com corpo inválido).
- **Não conta**: qualquer 4xx, incluindo 408 e 429, porque o serviço está respondendo, nem uma
  requisição que não chega a ser enviada porque a URL, o método, um header ou o body é inválido.
- **Contexto**: uma tentativa interrompida porque o `ctx` da requisição terminou também não conta.
  Se o `ctx` sempre termina antes do `Timeout`, um serviço travado não abre o circuit breaker.
- **Reinício da contagem**: acontece com um sucesso ou um 4xx. Por padrão, o tempo não importa: as
  falhas podem ser lentas ou espaçadas.
- **`CircuitBreakerResetInSeconds`**: opcional, no `RestClientConfig`. Também reinicia a contagem a
  cada intervalo, para esquecer falhas antigas. É um ciclo fixo, que pode reiniciar no meio de uma
  sequência de falhas. Use um valor bem maior que o tempo de 5 falhas seguidas: com `Timeout: 10`,
  elas levam 50 segundos, mais as esperas entre tentativas, e com um intervalo menor um serviço
  travado pode nunca abrir o circuit breaker.

A contagem é compartilhada por todas as chamadas do client, qualquer que seja a rota, e cada
nova tentativa soma. Use um client por serviço, para que um com falha não bloqueie os outros.

## Observabilidade

O SDK exporta traces e métricas OpenTelemetry. Traces e métricas são sinais independentes:
**as métricas vêm habilitadas por padrão** e podem ser coletadas em `/metrics` sem nenhuma
configuração, enquanto os traces precisam de um coletor OTLP.

| Variável | Obrigatória | Descrição |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Não | Endpoint do coletor OTLP — aceita `host:porta` ou URL completa (ex: `http://localhost:4318`). Habilita traces e o exportador OTLP de métricas |
| `OTEL_EXPORTER_OTLP_HEADERS` | Não | Headers no formato `chave=valor` separados por vírgula (ex: `api-key=secret,x-env=prod`) |
| `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` | Não | Substitui o endpoint apenas para o sinal de métricas. Padrão: `OTEL_EXPORTER_OTLP_ENDPOINT` |
| `OTEL_SERVICE_NAME` | Não | Nome do serviço reportado ao backend. Padrão: valor de `APP_NAME` |
| `OTEL_TRACES_ENABLED` | Não | Desliga os traces. Padrão `true` — os traces ainda exigem o endpoint do coletor |
| `OTEL_METRICS_ENABLED` | Não | Desliga as métricas, nos dois readers. Padrão `true` |
| `OTEL_METRICS_PROMETHEUS_ENABLED` | Não | Expõe as métricas em `/metrics` pelo registry do Prometheus. Padrão `true` |

### Combinações de sinais

| Configuração | Traces | `/metrics` | Métricas OTLP |
|---|---|---|---|
| Nada configurado (padrão) | desligado | **ligado** | desligado |
| `OTEL_EXPORTER_OTLP_ENDPOINT` configurado | ligado | ligado | ligado |
| Endpoint configurado, `OTEL_METRICS_PROMETHEUS_ENABLED=false` | ligado | desligado | ligado |
| Endpoint configurado, `OTEL_TRACES_ENABLED=false` | desligado | ligado | ligado |
| `OTEL_METRICS_ENABLED=false` e sem endpoint | desligado | desligado | desligado |

Com pelo menos um sinal habilitado, o SDK automaticamente:
- Emite métricas de servidor HTTP (`http.server.request.duration`, …) pelo próprio middleware, e de cliente HTTP (`http.client.request.duration`) via `otelhttp`
- Emite métricas das chamadas SQL e do pool de conexões (`db.sql.*`) via `otelsql`, e do pool do Redis (`db.client.connections.*`) via `redisotel`
- Emite métricas de mensageria, storage e panics recuperados pelos módulos do SDK
- Emite métricas de runtime do Go (memória, GC, goroutines) via `opentelemetry-contrib/instrumentation/runtime`
- Enriquece cada resource com `service.name`, `service.version` e `service.instance.id`

Um sinal desligado recebe um provider noop, então o código instrumentado continua válido e
apenas não reporta nada.

> **Atenção:** `OTEL_EXPORTER_OTLP_ENDPOINT` deve ser o endpoint base sem o caminho específico do sinal. O SDK adiciona automaticamente `/v1/traces` e `/v1/metrics`.

### Métricas

As métricas emitidas pelo SDK, as convenções de nome, unidade e cardinalidade, e como
registrar métricas de negócio — construindo `Attrs` uma vez, gauges observáveis, testes com
`monitoringtest` — estão documentadas, em inglês, em
[docs/observability/metrics.md](docs/observability/metrics.md).

### Dashboards e alertas

Dashboards do Grafana (HTTP, mensageria, armazenamento de dados, runtime Go) e regras de
alerta do Prometheus para essas métricas estão em [observability/](observability/README.md),
versionados junto com o código que emite as métricas. O CI falha quando algum deles consulta
uma métrica que o SDK não emite.

## Contribuições

Contribuições são bem-vindas! Por favor, leia o [Código de Conduta](CODE_OF_CONDUCT.md) antes de contribuir.

Para contribuir:
1. Faça um fork do repositório
2. Crie uma branch para sua feature (`git checkout -b feature/amazing-feature`)
3. Faça commit de suas mudanças (`git commit -m 'Add some amazing feature'`)
4. Faça push para a branch (`git push origin feature/amazing-feature`)
5. Abra um Pull Request

## Licença

Este projeto está licenciado sob a licença Apache 2.0 - veja o arquivo [LICENSE](LICENSE) para mais detalhes.


