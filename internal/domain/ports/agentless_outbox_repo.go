package ports

import "github.com/you/aiceberg_agent/internal/domain/entities"

// AgentlessOutboxRepo é o contrato de armazenamento da fila agentless.
// Requisitos:
// - Append não deve mutar a observação recebida.
// - ReadBatch retorna até n itens, sem removê-los.
// - Ack deve ser idempotente e ignorar IDs desconhecidos.
// - HasPending verifica os IDs indicados sem remover observações.
type AgentlessOutboxRepo interface {
	Append(obs entities.AgentlessObservation) error
	ReadBatch(n int) ([]entities.AgentlessObservation, error)
	Ack(ids []string) error
	HasPending(ids []string) (bool, error)
	Len() (items int, bytes int64)
}

// AgentlessOutboxAdmission bounds how many minimum-size observations could
// fit. Append still validates the actual serialized size.
type AgentlessOutboxAdmission interface {
	AdmissionState() (AgentlessOutboxUsage, error)
}

type AgentlessOutboxUsage struct {
	Items       int
	Bytes       int64
	ByteLimit   int64
	MaxNewItems int64
}

// AgentlessDeliveryReader optionally provides stream-safe, fair selection.
// Excluded streams stay pending; reading never acknowledges or removes data.
type AgentlessDeliveryReader interface {
	ReadDeliveryBatch(n int, ordinal uint64, excluded map[string]bool) ([]entities.AgentlessObservation, error)
}
