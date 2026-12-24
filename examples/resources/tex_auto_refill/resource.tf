resource "tex_auto_refill" "org" {
  enabled      = true
  below_cents  = 1000  # $10
  amount_cents = 5000  # $50
  cap_cents    = 30000 # $300 a month at most
}
