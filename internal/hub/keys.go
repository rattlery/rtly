package hub

import "context"

type KeyProof struct {
	Signature string
	Time      int64
}

func (p KeyProof) with(req map[string]any) map[string]any {
	if p.Signature != "" {
		req["signature"], req["time"] = p.Signature, p.Time
	}

	return req
}

func (c *Client) AddKey(
	ctx context.Context,
	pass, owner, key string,
	proof KeyProof,
) (Published, error) {
	return c.keyPost(
		ctx,
		"/v0/key/add",
		pass,
		proof.with(map[string]any{fieldOwner: owner, "key": key}),
	)
}

func (c *Client) RemoveKey(
	ctx context.Context,
	pass, owner, keyID string,
	proof KeyProof,
) (Published, error) {
	return c.keyPost(
		ctx,
		"/v0/key/remove",
		pass,
		proof.with(map[string]any{fieldOwner: owner, "key_id": keyID}),
	)
}

func (c *Client) KeyOff(
	ctx context.Context,
	pass, owner string,
	proof KeyProof,
) (Published, error) {
	return c.keyPost(ctx, "/v0/key/off", pass, proof.with(map[string]any{fieldOwner: owner}))
}

func (c *Client) RequireKey(ctx context.Context, pass, name string) (Published, error) {
	return c.keyPost(
		ctx,
		"/v0/key/required",
		pass,
		map[string]any{fieldName: name, "required": true},
	)
}
