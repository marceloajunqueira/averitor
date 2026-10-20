// Package aiproxy é o proxy de IA da plataforma (spec 004): todo tráfego de IA dos ambientes de edição passa por ele, que
// guarda a chave real, mede o consumo por app e pessoa e aplica a cota do plano e os tetos do tenant.
package aiproxy
