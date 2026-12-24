// LAN party launcher: the CoD4x server loads this in place of the game's own
// _callbacksetup. It passes every event on to the game's scripts, and unlocks
// everything for each player who joins.

CodeCallback_StartGameType()
{
	if ( isDefined( level.gametypestarted ) && level.gametypestarted )
		return;
	[[level.callbackStartGameType]]();
	level.gametypestarted = true;
}

CodeCallback_PlayerConnect()
{
	self endon( "disconnect" );
	self thread unlockEverything();
	[[level.callbackPlayerConnect]]();
}

CodeCallback_PlayerDisconnect()
{
	self notify( "disconnect" );
	[[level.callbackPlayerDisconnect]]();
}

CodeCallback_PlayerDamage( inflictor, attacker, damage, flags, means, weapon, point, dir, hitLoc, offset )
{
	self endon( "disconnect" );
	[[level.callbackPlayerDamage]]( inflictor, attacker, damage, flags, means, weapon, point, dir, hitLoc, offset );
}

CodeCallback_PlayerKilled( inflictor, attacker, damage, means, weapon, dir, hitLoc, offset, duration )
{
	self endon( "disconnect" );
	[[level.callbackPlayerKilled]]( inflictor, attacker, damage, means, weapon, dir, hitLoc, offset, duration );
}

CodeCallback_PlayerLastStand( inflictor, attacker, damage, means, weapon, dir, hitLoc, offset, duration )
{
	self endon( "disconnect" );
	[[level.callbackPlayerLastStand]]( inflictor, attacker, damage, means, weapon, dir, hitLoc, offset, duration );
}

// Every game mode calls this as it starts.
SetupCallbacks()
{
	SetDefaultCallbacks();
	level.iDFLAGS_RADIUS = 1;
	level.iDFLAGS_NO_ARMOR = 2;
	level.iDFLAGS_NO_KNOCKBACK = 4;
	level.iDFLAGS_PENETRATION = 8;
	level.iDFLAGS_NO_TEAM_PROTECTION = 16;
	level.iDFLAGS_NO_PROTECTION = 32;
	level.iDFLAGS_PASSTHRU = 64;
}

SetDefaultCallbacks()
{
	level.callbackStartGameType = maps\mp\gametypes\_globallogic::Callback_StartGameType;
	level.callbackPlayerConnect = maps\mp\gametypes\_globallogic::Callback_PlayerConnect;
	level.callbackPlayerDisconnect = maps\mp\gametypes\_globallogic::Callback_PlayerDisconnect;
	level.callbackPlayerDamage = maps\mp\gametypes\_globallogic::Callback_PlayerDamage;
	level.callbackPlayerKilled = maps\mp\gametypes\_globallogic::Callback_PlayerKilled;
	level.callbackPlayerLastStand = maps\mp\gametypes\_globallogic::Callback_PlayerLastStand;
}

// For a map that can't play the chosen mode: go back to deathmatch.
AbortLevel()
{
	level.callbackStartGameType = ::callbackVoid;
	level.callbackPlayerConnect = ::callbackVoid;
	level.callbackPlayerDisconnect = ::callbackVoid;
	level.callbackPlayerDamage = ::callbackVoid;
	level.callbackPlayerKilled = ::callbackVoid;
	level.callbackPlayerLastStand = ::callbackVoid;
	setDvar( "g_gametype", "dm" );
	exitLevel( false );
}

callbackVoid()
{
}

unlockEverything()
{
	self endon( "disconnect" );
	self waittill( "begin" );
	self.lanUnlocked = 0;

	// UNLOCKS

	// The five custom classes hold nothing until they are first saved.
	for ( i = 200; i < 250; i += 10 )
	{
		if ( self getStat( i ) > 0 )
			continue;
		self changeStat( i + 1, 25 ); // M16A4
		self changeStat( i + 2, 0 );
		self changeStat( i + 3, 0 ); // M9
		self changeStat( i + 4, 0 );
		self changeStat( i + 5, 176 ); // Special Grenades x3
		self changeStat( i + 6, 160 ); // Stopping Power
		self changeStat( i + 7, 154 ); // Extreme Conditioning
		self changeStat( i + 8, 101 ); // flash grenade
		self changeStat( i + 9, 0 );
		self changeStat( i, 1 );
	}
	logPrint( "LANUNLOCK;" + self.name + ";" + self.lanUnlocked + "\n" );
}

// Adds to what the player has, and never takes anything away.
unlockStat( stat, bits )
{
	// Perks and classes are simply on, in one of two ways; guns hold a bit for each part.
	if ( stat < 2000 && self getStat( stat ) > 0 )
		return;
	self changeStat( stat, self getStat( stat ) | bits );
}

changeStat( stat, value )
{
	if ( self getStat( stat ) == value )
		return;
	self setStat( stat, value );
	self.lanUnlocked++;
	if ( self.lanUnlocked % 8 == 0 )
		wait 0.05; // a few at a time, so the player's connection keeps up
}
