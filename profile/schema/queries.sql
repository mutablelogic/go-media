-- profile.audio_insert
INSERT INTO ${"schema"}."audio" (
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts"
) VALUES (
	@name,
	@bitrate,
	@profile,
	@sample_rate,
	@sample_format,
	@channel_layout,
	@opts
) RETURNING
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts";

-- profile.audio_get
SELECT
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts"
FROM
	${"schema"}."audio"
WHERE
	"id" = @id;

-- profile.audio_delete
DELETE FROM
	${"schema"}."audio"
WHERE
	"id" = @id
RETURNING
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts";


-- profile.audio_update
UPDATE
	${"schema"}."audio"
SET
	${patch}
WHERE
	"id" = @id
RETURNING
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts";

-- profile.audio_upsert
INSERT INTO ${"schema"}."audio" (
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts"
) VALUES (
	@id,
	@name,
	@bitrate,
	@profile,
	@sample_rate,
	@sample_format,
	@channel_layout,
	@opts
) ON CONFLICT ("id") DO UPDATE SET
	"codec" = EXCLUDED."codec",
	"bitrate" = EXCLUDED."bitrate",
	"profile" = EXCLUDED."profile",
	"sample_rate" = EXCLUDED."sample_rate",
	"sample_format" = EXCLUDED."sample_format",
	"channel_layout" = EXCLUDED."channel_layout",
	"opts" = EXCLUDED."opts"
RETURNING
	"id",
	"codec",
	"bitrate",
	"profile",
	"sample_rate",
	"sample_format",
	"channel_layout",
	"opts";
