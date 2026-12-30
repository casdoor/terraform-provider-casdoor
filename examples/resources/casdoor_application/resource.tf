resource "casdoor_application" "portal" {
  name          = "app-acme-portal"
  organization  = casdoor_organization.acme.name
  display_name  = "Acme Portal"
  cert          = casdoor_cert.acme.name
  redirect_uris = ["https://portal.acme.example.com/callback"]
  grant_types   = ["authorization_code", "refresh_token"]

  enable_password = true
  enable_sign_up  = true

  providers = [
    {
      name        = casdoor_provider.github.name
      owner       = "admin"
      can_sign_in = true
      can_sign_up = true
      rule        = "None"
    },
  ]

  # The lists are authoritative: include every item the page should show.
  signup_items = [
    { name = "ID", visible = false, required = true, rule = "Random" },
    { name = "Username", visible = true, required = true, rule = "None" },
    { name = "Display name", visible = true, required = true, rule = "None" },
    { name = "Password", visible = false, required = false, rule = "None" },
    { name = "Confirm password", visible = false, required = false, rule = "None" },
    { name = "Email", visible = true, required = true, rule = "None" },
    { name = "Phone", visible = false, required = false, rule = "None" },
    { name = "Agreement", visible = false, required = false, rule = "None" },
    { name = "Tag", visible = false, required = false, rule = "None" },
    { name = "Languages", visible = false, required = false, rule = "None" },
  ]

  signin_items = [
    { name = "Back button", visible = true },
    { name = "Languages", visible = false },
    { name = "Logo", visible = true },
    { name = "Signin methods", visible = true },
    { name = "Username", visible = true },
    { name = "Password", visible = false },
    { name = "Verification code", visible = true },
    { name = "Agreement", visible = false },
    { name = "Forgot password?", visible = false },
    { name = "Login button", visible = true },
    { name = "Signup link", visible = true },
    { name = "Providers", visible = false },
  ]
}

output "portal_client_id" {
  value = casdoor_application.portal.client_id
}

output "portal_client_secret" {
  value     = casdoor_application.portal.client_secret
  sensitive = true
}
