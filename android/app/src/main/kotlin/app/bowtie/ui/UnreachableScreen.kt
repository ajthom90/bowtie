package app.bowtie.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import app.bowtie.BowtieColors
import app.bowtie.BowtieDimens
import app.bowtie.BowtieType
import app.bowtie.core.ViewerErrors
import app.bowtie.core.vm.AppViewModel

/**
 * The saved sign-in couldn't be checked because the server didn't answer.
 * The sign-in is kept: Try again re-checks it, Change server starts over.
 */
@Composable
fun UnreachableScreen(
    appViewModel: AppViewModel,
    modifier: Modifier = Modifier,
) {
    Column(
        modifier = modifier
            .fillMaxSize()
            .background(BowtieColors.bg)
            .padding(BowtieDimens.screenPadding),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(
            text = ViewerErrors.CANT_REACH_SERVER,
            style = BowtieType.body,
            color = BowtieColors.text,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.height(24.dp))
        Button(
            onClick = { appViewModel.retry() },
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(BowtieDimens.cornerRadius),
            colors = ButtonDefaults.buttonColors(
                containerColor = BowtieColors.amber,
                contentColor = BowtieColors.bg,
            ),
        ) {
            Text("Try again")
        }
        Spacer(Modifier.height(12.dp))
        TextButton(onClick = { appViewModel.changeServer() }) {
            Text(text = "Change server", color = BowtieColors.dim)
        }
    }
}
