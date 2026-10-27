// Package agent é o servidor do agente de host (`averitor agent`): uma API HTTPS estreita que a central usa para operar os
// ambientes de um host remoto. Reusa o cliente Docker local e não expõe nenhuma rota de passagem ao Docker.
package agent
